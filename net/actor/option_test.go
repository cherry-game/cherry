package cherryActor

import (
	"testing"
	"time"

	ctimeWheel "github.com/cherry-game/cherry/extend/time_wheel"
)

func TestNewSystemDefaults(t *testing.T) {
	s := NewSystem()

	if s.callTimeout != 3*time.Second {
		t.Fatalf("callTimeout = %v, want 3s", s.callTimeout)
	}
	if s.arrivalTimeOut != 100 {
		t.Fatalf("arrivalTimeOut = %d, want 100", s.arrivalTimeOut)
	}
	if s.executionTimeout != 100 {
		t.Fatalf("executionTimeout = %d, want 100", s.executionTimeout)
	}
	if s.timerTick != ctimeWheel.DefaultTick {
		t.Fatalf("timerTick = %v, want %v", s.timerTick, ctimeWheel.DefaultTick)
	}
	if s.timerHint != 1024 {
		t.Fatalf("timerHint = %d, want 1024", s.timerHint)
	}
}

func TestWithArrivalTimeout(t *testing.T) {
	tests := []struct {
		name string
		ms   int64
		want int64
	}{
		{"zero keeps default", 0, 100},
		{"one keeps default", 1, 100},
		{"two applies", 2, 2},
		{"fifty applies", 50, 50},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewSystem(WithArrivalTimeout(tt.ms))
			if s.arrivalTimeOut != tt.want {
				t.Fatalf("arrivalTimeOut = %d, want %d", s.arrivalTimeOut, tt.want)
			}
		})
	}
}

func TestWithExecutionTimeout(t *testing.T) {
	tests := []struct {
		name string
		ms   int64
		want int64
	}{
		{"zero keeps default", 0, 100},
		{"one keeps default", 1, 100},
		{"two applies", 2, 2},
		{"fifty applies", 50, 50},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewSystem(WithExecutionTimeout(tt.ms))
			if s.executionTimeout != tt.want {
				t.Fatalf("executionTimeout = %d, want %d", s.executionTimeout, tt.want)
			}
		})
	}
}

func TestWithTimerTick(t *testing.T) {
	s := NewSystem(WithTimerTick(time.Millisecond))
	if s.timerTick != ctimeWheel.DefaultTick {
		t.Fatalf("timerTick = %v, want clamped to %v", s.timerTick, ctimeWheel.DefaultTick)
	}

	s = NewSystem(WithTimerTick(50 * time.Millisecond))
	if s.timerTick != 50*time.Millisecond {
		t.Fatalf("timerTick = %v, want 50ms", s.timerTick)
	}
}

func TestWithTimerHint(t *testing.T) {
	tests := []struct {
		name string
		in   int
		want int
	}{
		{"zero keeps default", 0, 1024},
		{"negative keeps default", -1, 1024},
		{"positive applies", 4096, 4096},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewSystem(WithTimerHint(tt.in))
			if s.timerHint != tt.want {
				t.Fatalf("timerHint = %d, want %d", s.timerHint, tt.want)
			}
		})
	}
}

func TestWithCallTimeout(t *testing.T) {
	s := NewSystem(WithCallTimeout(5 * time.Second))
	if s.callTimeout != 5*time.Second {
		t.Fatalf("callTimeout = %v, want 5s", s.callTimeout)
	}
}
