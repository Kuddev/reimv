package app

import (
	"math"
	"strings"
	"time"

	"github.com/Kuddev/reimv/internal/uiapi"
)

const (
	installRateWindow = 3 * time.Second
	installRateSample = time.Second / 4
)

type installReading struct {
	at    time.Duration
	bytes int64
}

// Card-local observations, never pointers into the current task snapshot.
type installTransfer struct {
	task, step, detail string
	inactive           bool
	started            time.Time
	index              int
	total              int64
	last               installReading
	samples            [installRateWindow/installRateSample + 1]installReading
	n                  int
	rate               float64
	eta                time.Duration
}

func (t *installTransfer) observe(task *uiapi.Task, index int, now time.Duration) (float64, time.Duration) {
	var s uiapi.Step
	if index < len(task.Steps) {
		s = task.Steps[index]
	}
	if task.State != "running" || task.ActionRequired != nil || task.Error != "" ||
		s.State != "running" || s.Bytes < 0 || (s.Total > 0 && s.Bytes >= s.Total) {
		*t = installTransfer{task: task.ID, step: s.ID, index: index, inactive: true}
		return 0, 0
	}

	// A resume or retry can republish an old checkpoint before fresh bytes arrive.
	same := t.task == task.ID && t.index == index && t.step == s.ID
	restart := same && (t.inactive || (t.n > 0 && (t.started != task.Started || s.Bytes < t.last.bytes)))
	if !same || restart || t.n == 0 || t.detail != s.Detail || t.total != s.Total || now < t.last.at {
		*t = installTransfer{task: task.ID, started: task.Started, step: s.ID, index: index, detail: s.Detail, total: s.Total}
	} else if s.Bytes == t.last.bytes {
		if now-t.last.at >= installRateWindow {
			return 0, 0
		}
		return t.rate, t.eta
	}
	// Task.Updated marks step transitions, not individual byte updates.
	t.last = installReading{now, s.Bytes}
	for t.n > 0 && now-t.samples[0].at > installRateWindow {
		t.n = copy(t.samples[:], t.samples[1:t.n])
	}
	if t.n == 0 || now-t.samples[t.n-1].at >= installRateSample {
		t.samples[t.n] = t.last
		t.n++
	}
	if restart {
		return 0, 0
	}

	// Native preparation already samples whole seconds. Runtime downloads
	// report individual callbacks; use the byte window there or for missing
	// rates, never a moving average of already averaged backend rates.
	rate, eta := s.Rate, s.ETA
	var measured float64
	if dt := now - t.samples[0].at; dt >= time.Second {
		measured = float64(s.Bytes-t.samples[0].bytes) / dt.Seconds()
	}
	if strings.HasPrefix(task.ID, "runtime:") {
		rate, eta = measured, 0
	} else if !(rate > 0 && rate < math.MaxInt64) {
		rate = measured
	} else if measured > 0 && t.rate > 0 && (rate > 2*max(measured, t.rate) || rate*2 < min(measured, t.rate)) {
		// Reject a spike only when both recent bytes and the prior rate disagree.
		rate, eta = measured, 0
	}
	if task.ETA > 0 {
		eta = task.ETA
	} else if rate > 0 && s.Total > s.Bytes {
		seconds := float64(s.Total-s.Bytes) / rate
		if seconds < float64(math.MaxInt64)/float64(time.Second) &&
			(eta <= 0 || (measured > 0 && (eta.Seconds() > 2*seconds || eta.Seconds()*2 < seconds))) {
			eta = time.Duration(seconds * float64(time.Second))
		}
	}
	t.rate, t.eta = rate, eta
	return rate, eta
}
