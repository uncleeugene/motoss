package main

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"time"
)

// runLock keeps two motoss runs from working on the same inbound,
// outbound and message base at once (say, the mailer starting a toss
// while cron runs a scan). The operating system releases the lock if the
// process dies, so a crashed run never leaves it behind.
type runLock struct{ f *os.File }

// errLocked is returned by tryLock when another process holds the lock.
var errLocked = fmt.Errorf("locked")

// acquireLock takes the lock at path, waiting up to wait for another run
// to finish. notify is called once if the lock is busy.
func acquireLock(path string, wait time.Duration, notify func(holder string)) (*runLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	notified := false
	for {
		err := tryLock(f)
		if err == nil {
			break
		}
		if err != errLocked {
			f.Close()
			return nil, fmt.Errorf("locking %s: %w", path, err)
		}
		holder := lockHolder(path)
		if !time.Now().Before(deadline) {
			f.Close()
			return nil, fmt.Errorf("another motoss run%s is still working (lock %s); gave up after %s", holder, path, wait)
		}
		if !notified && notify != nil {
			notify(holder)
			notified = true
		}
		time.Sleep(min(250*time.Millisecond, time.Until(deadline)+time.Millisecond))
	}
	// Record who holds it, for the message another run prints.
	if err := f.Truncate(0); err == nil {
		f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	}
	return &runLock{f}, nil
}

// lockHolder describes the process named in the lock file, if any.
func lockHolder(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if pid, err := strconv.Atoi(string(bytes.TrimSpace(data))); err == nil && pid > 0 {
		return fmt.Sprintf(" (pid %d)", pid)
	}
	return ""
}

// release unlocks. The file stays: removing it would race with a run
// that has just opened it.
func (l *runLock) release() {
	l.f.Truncate(0)
	unlock(l.f)
	l.f.Close()
}
