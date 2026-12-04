package cherryActor

import (
	"time"

	ctimeWheel "github.com/cherry-game/cherry/extend/time_wheel"
)

// Option configures a System at construction time.
type Option func(*System)

// WithTimerTick sets the time wheel tick. Must be configured before start.
func WithTimerTick(d time.Duration) Option {
	return func(p *System) {
		if d < ctimeWheel.DefaultTick {
			d = ctimeWheel.DefaultTick
		}
		p.timerTick = d
	}
}

// WithTimerHint sets the time wheel nodeMap pre-alloc hint.
func WithTimerHint(n int) Option {
	return func(p *System) {
		if n > 0 {
			p.timerHint = n
		}
	}
}

// WithCallTimeout sets the RPC call timeout.
func WithCallTimeout(d time.Duration) Option {
	return func(p *System) {
		p.callTimeout = d
	}
}

// WithArrivalTimeout sets the message arrival timeout in milliseconds.
func WithArrivalTimeout(ms int64) Option {
	return func(p *System) {
		if ms > 1 {
			p.arrivalTimeOut = ms
		}
	}
}

// WithExecutionTimeout sets the handler execution timeout in milliseconds.
func WithExecutionTimeout(ms int64) Option {
	return func(p *System) {
		if ms > 1 {
			p.executionTimeout = ms
		}
	}
}
