// Package cherryTime code from: https://github.com/golang-module/carbon
package cherryTime

import (
	"strconv"
	"time"

	cerr "github.com/cherry-game/cherry/error"
)

const (
	YearsPerMillennium         = 1000     // 1000 years per millennium
	YearsPerCentury            = 100      // 100 years per century
	YearsPerDecade             = 10       // 10 years per decade
	QuartersPerYear            = 4        // 4 quarters per year
	MonthsPerYear              = 12       // 12 months per year
	MonthsPerQuarter           = 3        // 3 months per quarter
	WeeksPerNormalYear         = 52       // 52 weeks per normal year
	weeksPerLongYear           = 53       // 53 weeks per long year
	WeeksPerMonth              = 4        // 4 weeks per month
	DaysPerLeapYear            = 366      // 366 days per leap year
	DaysPerNormalYear          = 365      // 365 days per normal year
	DaysPerWeek                = 7        // 7 days per week
	HoursPerWeek               = 168      // 168 hours per week
	HoursPerDay                = 24       // 24 hours per day
	MinutesPerDay              = 1440     // 1440 minutes per day
	MinutesPerHour             = 60       // 60 minutes per hour
	SecondsPerWeek             = 604800   // 604800 seconds per week
	SecondsPerDay              = 86400    // 86400 seconds per day
	SecondsPerHour             = 3600     // 3600 seconds per hour
	SecondsPerMinute           = 60       // 60 seconds per minute
	MillisecondsPerSecond      = 1000     // 1000 milliseconds per second
	MillisecondsPerMinute      = 60000    // 60000 milliseconds per minute
	MillisecondsPerDay         = 86400000 // 86400000 milliseconds per day
	MillisecondsPerHour        = 3600000  // 3600000 milliseconds per hour
	MicrosecondsPerMillisecond = 1000     // 1000 microseconds per millisecond
	MicrosecondsPerSecond      = 1000000  // 1000000 microseconds per second

	WeeksPerLongYear = 53 // 53 weeks per long year

	DateTimeMillisecondFormat = "2006-01-02 15:04:05.000"
	DateTimeFormat            = "2006-01-02 15:04:05"
	DateFormat                = "2006-01-02"
	TimeFormat                = "15:04:05"
	ShortDateTimeFormat       = "20060102150405"
	ShortDateFormat           = "20060102"
	ShortTimeFormat           = "150405"
)

type CherryTime struct {
	time.Time
}

func NewTime(tt time.Time, setGlobal bool) CherryTime {
	ct := CherryTime{}

	if setGlobal {
		ct.Time = tt.In(OffsetLocation()).Add(time.Duration(offsetTime.Load()))
	} else {
		ct.Time = tt
	}

	return ct
}

func NewSecond(second int64, isSetGlobal ...bool) CherryTime {
	if len(isSetGlobal) > 0 {
		return NewTime(time.Unix(second, 0), isSetGlobal[0])
	}

	return NewTime(time.Unix(second, 0), false)
}

func NewMillisecond(millisecond int64, isSetGlobal ...bool) CherryTime {
	if len(isSetGlobal) > 0 {
		return NewTime(time.UnixMilli(millisecond), isSetGlobal[0])
	}

	return NewTime(time.UnixMilli(millisecond), false)
}

func Now() CherryTime {
	return NewTime(time.Now(), true)
}

func Yesterday() CherryTime {
	t := time.Now().AddDate(0, 0, -1)
	return NewTime(t, true)
}

func Tomorrow() CherryTime {
	t := Now().AddDate(0, 0, 1)
	return NewTime(t, true)
}

// CreateFromTimestamp creates a CherryTime from a timestamp.
func CreateFromTimestamp(timestamp int64) CherryTime {
	var ts int64

	switch len(strconv.FormatInt(timestamp, 10)) {
	case 10:
		ts = timestamp
	case 13:
		ts = timestamp / 1e3
	case 16:
		ts = timestamp / 1e6
	case 19:
		ts = timestamp / 1e9
	default:
		ts = 0
	}

	t := time.Unix(ts, 0)
	return NewTime(t, false)
}

// CreateFromDateTime creates a CherryTime from year, month, day, hour, minute and second.
func CreateFromDateTime(year int, month int, day int, hour int, minute int, second int) CherryTime {
	t := time.Date(year, time.Month(month), day, hour, minute, second, 0, OffsetLocation())
	return NewTime(t, false)
}

// CreateFromDate creates a CherryTime from year, month and day in the current timezone.
func CreateFromDate(year int, month int, day int) CherryTime {
	now := Now()
	t := time.Date(year, time.Month(month), day, now.Hour(), now.Minute(), now.Second(), 0, now.Location())
	return NewTime(t, false)
}

// CreateFromTime creates a CherryTime from hour, minute and second in the current timezone.
func CreateFromTime(hour int, minute int, second int) CherryTime {
	now := Now()
	t := time.Date(now.Year(), now.Time.Month(), now.Day(), hour, minute, second, 0, now.Location())
	return NewTime(t, false)
}

// ParseByDuration parses a duration string.
func ParseByDuration(duration string) (time.Duration, error) {
	td, err := time.ParseDuration(duration)
	if err != nil {
		err = cerr.Errorf("invalid duration %s", duration)
	}
	return td, err
}

// GetAbsValue returns the absolute value.
func GetAbsValue(value int64) int64 {
	return (value ^ value>>31) - value>>31
}
