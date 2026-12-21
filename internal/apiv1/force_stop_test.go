package apiv1

import (
	"context"
	"testing"

	pb "github.com/Kuddev/reimv/api/sinapis/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestForceStopRequiresOperateAndConfirmation(t *testing.T) {
	stop, _ := route("stop")
	if policy, ok := route("force-stop"); !ok || policy != stop || !policy.write {
		t.Fatal("force-stop must use the audited stop route", policy)
	}
	backend := &captureBackend{}
	s := &Server{Backend: backend, Audit: noopAudit{}}
	for _, tc := range []struct {
		scope, action, id string
		force             bool
		want              codes.Code
	}{
		{"read", "force-stop", "phone", true, codes.PermissionDenied},
		{"operate", "stop", "phone", true, codes.InvalidArgument},
		{"operate", "force-stop", "phone", false, codes.InvalidArgument},
		{"operate", "force-stop", " ", true, codes.InvalidArgument},
		{"operate", "force-stop", "phone", true, codes.OK},
	} {
		ctx := context.WithValue(t.Context(), principalKey{}, Principal{Scopes: []string{tc.scope}})
		err := s.run("Vms", &pb.Operation{Action: tc.action, Id: tc.id, Force: tc.force}, &noopUpdateStream{ctx: ctx})
		if status.Code(err) != tc.want || (tc.want != codes.OK && backend.got.Action != "") {
			t.Fatal(tc, err, backend.got)
		}
	}
	if backend.got.Action != "force-stop" || !backend.got.Force || backend.got.ID != "phone" {
		t.Fatal(backend.got)
	}
}
