//go:build !windows && !linux

package daemon

import (
	"context"
	"time"
)

func (*Manager) requestPhoneClockForGeneration(*process, uint64, context.Context, time.Duration) {}
