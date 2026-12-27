/*
Copyright 2026 The ide-workspaces Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package backup

import (
	"hash/fnv"
	"time"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

// Next returns the first time after t at which a schedule is due (FP14-F-07): at its hour in UTC,
// in a minute derived from key, so the workspaces of a cluster spread over the hour.
func Next(s idev1alpha1.BackupSchedule, key string, t time.Time) time.Time {
	t = t.UTC()
	next := time.Date(t.Year(), t.Month(), t.Day(), int(s.Hour), minute(key), 0, 0, time.UTC)
	for !next.After(t) || (s.Frequency == idev1alpha1.BackupWeekly && next.Weekday() != time.Weekday(s.Weekday)) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// Matches reports whether t is a time of the schedule; a time planned before the schedule changed
// is not.
func Matches(s idev1alpha1.BackupSchedule, key string, t time.Time) bool {
	return Next(s, key, t.Add(-time.Second)).Equal(t)
}

func minute(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32() % 60)
}
