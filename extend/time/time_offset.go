package cherryTime

import (
	"sync/atomic"
	"time"
)

var (
	offsetTime     atomic.Int64                  // global offset duration
	offsetLocation atomic.Pointer[time.Location] // global offset location
)

func init() {
	_ = SetOffsetLocation("Local")
}

func AddOffsetTime(t time.Duration) {
	offsetTime.Store(int64(t))
}

func SubOffsetTime(t time.Duration) {
	offsetTime.Store(int64(-t))
}

func SetOffsetLocation(name string) error {
	location, err := time.LoadLocation(name)
	if err != nil {
		return err
	}

	offsetLocation.Store(location)
	return nil
}

// OffsetLocation returns the current global offset location.
func OffsetLocation() *time.Location {
	if location := offsetLocation.Load(); location != nil {
		return location
	}
	return time.Local
}
