package adb

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vex-language/vex-lang/compiler/filelock"
)

// How long [LockDevice] waits for a device another run holds when
// $VEX_DEVICE_LOCK_WAIT doesn't say.
const defaultLockWait = 10 * time.Minute

// How often [LockDevice] tries again while it waits.
var lockPoll = 2 * time.Second

// Returns the folder of the device locks: $VEX_DEVICE_LOCK_DIR, else
// ~/.vex/device-locks, which other tools that drive the same devices use.
func lockDir() (string, error) {
	if dir := os.Getenv("VEX_DEVICE_LOCK_DIR"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".vex", "device-locks"), nil
}

// Returns how long to wait for a held device: $VEX_DEVICE_LOCK_WAIT, as a
// duration such as 10m or a number of seconds, else [defaultLockWait].
func lockWait() (time.Duration, error) {
	v := os.Getenv("VEX_DEVICE_LOCK_WAIT")
	if v == "" {
		return defaultLockWait, nil
	}
	if d, err := time.ParseDuration(v); err == nil && d >= 0 {
		return d, nil
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		return time.Duration(n) * time.Second, nil
	}
	return 0, fmt.Errorf("$VEX_DEVICE_LOCK_WAIT is %q; give a duration such as 10m or a number of seconds", v)
}

// Waits until this process holds the lock of the device [serial], an
// exclusive lock on <dir>/<serial>.lock that every run driving the device
// takes before it installs, copies or runs anything there, and returns the
// function that releases it. The file says who holds it, as key=value
// lines (holder, pid, start, purpose, until), [expect] after the start
// when it is given. It is emptied when released, never removed, and a
// process that ends lets go of it. When the wait runs out, the error
// names the holder.
func LockDevice(serial, holder, purpose string, expect time.Duration) (unlock func(), err error) {
	dir, err := lockDir()
	if err != nil {
		return nil, err
	}
	wait, err := lockWait()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, serial+".lock")
	deadline := time.Now().Add(wait)
	for {
		f, release, ok, err := filelock.TryLockFile(path)
		if err != nil {
			return nil, fmt.Errorf("locking device %s: %w", serial, err)
		}
		if ok {
			now := time.Now().UTC()
			lines := []string{
				"holder=" + holder,
				"pid=" + strconv.Itoa(os.Getpid()),
				"start=" + now.Format(time.RFC3339),
				"purpose=" + strings.ReplaceAll(purpose, "\n", " "),
			}
			if expect > 0 {
				lines = append(lines, "until="+now.Add(expect).Format(time.RFC3339))
			}
			if err := f.Truncate(0); err == nil {
				f.WriteAt([]byte(strings.Join(lines, "\n")+"\n"), 0)
			}
			return func() {
				f.Truncate(0)
				release()
			}, nil
		}
		if !time.Now().Before(deadline) {
			who := describeHolder(path)
			return nil, fmt.Errorf("device %s is in use%s; waited %v for it (set $VEX_DEVICE_LOCK_WAIT to wait longer)", serial, who, wait)
		}
		time.Sleep(min(lockPoll, time.Until(deadline)+time.Millisecond))
	}
}

// Returns what the lock file at [path] says about its holder, such as
// " by vex-ui (pid 123, since 2026-12-10T09:53:57Z: e2e tests)", or "".
func describeHolder(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	kv := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			kv[k] = v
		}
	}
	if kv["holder"] == "" {
		return ""
	}
	s := " by " + kv["holder"]
	var details []string
	if kv["pid"] != "" {
		details = append(details, "pid "+kv["pid"])
	}
	if kv["start"] != "" {
		details = append(details, "since "+kv["start"])
	}
	if kv["until"] != "" {
		details = append(details, "until "+kv["until"])
	}
	if len(details) > 0 {
		s += " (" + strings.Join(details, ", ")
		if kv["purpose"] != "" {
			s += ": " + kv["purpose"]
		}
		s += ")"
	} else if kv["purpose"] != "" {
		s += " (" + kv["purpose"] + ")"
	}
	return s
}
