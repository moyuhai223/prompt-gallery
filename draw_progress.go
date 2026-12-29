package main

import (
	"context"
	"sync"
	"sync/atomic"
)

// Live phases are transient. Never take workers.Mutex while listJobs holds
// a database transaction: cancellation holds that mutex before entering SQL.
var runningDraws sync.Map // int64 job ID -> *jobProgress
type progressKey struct{}
type jobProgress struct {
	attempt int
	phase   atomic.Value
}

func setJobStage(ctx context.Context, phase string) {
	if p, ok := ctx.Value(progressKey{}).(*jobProgress); ok {
		p.phase.Store(phase)
	}
}
func jobStage(id int64, attempt int, state string) string {
	if state != "running" {
		return state
	}
	if value, ok := runningDraws.Load(id); ok {
		p := value.(*jobProgress)
		if phase, ok := p.phase.Load().(string); ok && p.attempt == attempt {
			return phase
		}
	}
	return "preparing"
}
