package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/Kuddev/sinapis/internal/agentproto"
	"github.com/Kuddev/sinapis/internal/engine"
	"github.com/Kuddev/sinapis/internal/guest"
	"github.com/Kuddev/sinapis/internal/vm"
)

// A probe belongs to one process generation. Only the compatibility
// transport publishes a vphoned HTTP endpoint.
type guestProbe interface {
	Health(context.Context) error
	Shutdown(context.Context) error
}

var guestProbes = map[vm.GuestProfileID]func(*nativeChannels, *vm.Spec) (guestProbe, error){
	vm.IOSARM64: bindIOS,
	vm.MacOSARM64: func(s *nativeChannels, spec *vm.Spec) (guestProbe, error) {
		spec.Endpoint = ""
		return agentProbe{os: "macos", dial: s.dialGuest}, nil
	},
}

type iosProbe struct {
	client *guest.Client
	spec   vm.Spec
}

func bindIOS(s *nativeChannels, spec *vm.Spec) (guestProbe, error) {
	bridge, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	spec.Endpoint = "http://" + bridge.Addr().String()
	s.client = guest.NewWithDialer(func(ctx context.Context, _, _ string) (net.Conn, error) {
		return s.dialGuest(ctx, 1339)
	})
	s.http = &http.Server{Handler: s.client.BridgeHandler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, WriteTimeout: 10 * time.Minute, MaxHeaderBytes: 64 << 10}
	s.wg.Add(1)
	go func() { defer s.wg.Done(); _ = s.http.Serve(bridge) }()
	return iosProbe{client: s.client, spec: *spec}, nil
}

func (p iosProbe) Health(ctx context.Context) error {
	_, err := p.client.Health(ctx)
	return err
}

func (p iosProbe) Shutdown(ctx context.Context) error {
	return engine.Shutdown(ctx, p.spec)
}

type agentProbe struct {
	os   string
	dial func(context.Context, uint32) (net.Conn, error)
}

// Open a fresh stream so a reset or failed handshake cannot leave the
// next readiness check bound to an obsolete session.
func (p agentProbe) call(ctx context.Context, method string) ([]byte, error) {
	conn, err := p.dial(ctx, agentproto.Port)
	if err != nil {
		return nil, err
	}
	session, err := agentproto.Connect(ctx, conn, "")
	if err != nil {
		return nil, err
	}
	defer session.Close()
	if got := session.Handshake().Os; got != p.os {
		return nil, fmt.Errorf("客体代理报告系统 %q，期望 %q", got, p.os)
	}
	return session.Call(ctx, method, nil)
}

func (p agentProbe) Health(ctx context.Context) error {
	reply, err := p.call(ctx, "health")
	if err != nil {
		return err
	}
	if string(reply) != "ok" {
		return errors.New("客体代理未确认健康状态")
	}
	return nil
}

func (p agentProbe) Shutdown(ctx context.Context) error {
	_, err := p.call(ctx, "system.shutdown")
	return err
}
