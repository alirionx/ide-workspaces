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

package auth

import (
	"sync"
	"time"
)

// maxLimiterKeys bounds the memory of a limiter; when it is full, expired windows are dropped and,
// if that is not enough, the whole table is reset (an attacker cycling addresses cannot exhaust
// memory, at worst lose their own counters).
const maxLimiterKeys = 100_000

// Limiter counts events per key in a fixed window (FP4-F-14). It lives in the memory of one
// replica: with several replicas the effective limit is the limit times the number of replicas,
// which keeps the web UI free of shared state (NF-25).
type Limiter struct {
	limit  int
	window time.Duration

	mu      sync.Mutex
	windows map[string]*limiterWindow
}

type limiterWindow struct {
	start time.Time
	count int
}

// NewLimiter allows limit events per key and window.
func NewLimiter(limit int, window time.Duration) *Limiter {
	return &Limiter{limit: limit, window: window, windows: map[string]*limiterWindow{}}
}

// Allowed reports whether the key has events left in its current window, without counting one.
func (l *Limiter) Allowed(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	w, ok := l.windows[key]
	return !ok || now.Sub(w.start) >= l.window || w.count < l.limit
}

// Add counts one event for the key and reports whether it was within the limit.
func (l *Limiter) Add(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	w, ok := l.windows[key]
	if !ok || now.Sub(w.start) >= l.window {
		if !ok && len(l.windows) >= maxLimiterKeys {
			l.prune(now)
		}
		w = &limiterWindow{start: now}
		l.windows[key] = w
	}
	w.count++
	return w.count <= l.limit
}

// Reset forgets the key, e.g. after a successful sign-in.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.windows, key)
}

// RetryAfter returns how long the key has to wait until its window ends.
func (l *Limiter) RetryAfter(key string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	w, ok := l.windows[key]
	if !ok {
		return 0
	}
	return max(0, l.window-now.Sub(w.start))
}

func (l *Limiter) prune(now time.Time) {
	for k, w := range l.windows {
		if now.Sub(w.start) >= l.window {
			delete(l.windows, k)
		}
	}
	if len(l.windows) >= maxLimiterKeys {
		l.windows = map[string]*limiterWindow{}
	}
}
