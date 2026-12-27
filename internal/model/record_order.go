package model

import "time"

// RecordBefore orders dated records newest first, then undated records.
// RFC3339 timestamps may have different offsets or fractional precision.
func RecordBefore(left, right *Record) bool {
	if left.EventTime == nil || right.EventTime == nil {
		if left.EventTime == right.EventTime {
			return left.ID < right.ID
		}
		return left.EventTime != nil
	}
	if *left.EventTime != *right.EventTime {
		lt, _ := time.Parse(time.RFC3339Nano, *left.EventTime)
		rt, _ := time.Parse(time.RFC3339Nano, *right.EventTime)
		if !lt.Equal(rt) {
			return lt.After(rt)
		}
	}
	return left.ID < right.ID
}
