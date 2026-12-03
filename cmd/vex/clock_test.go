package main

import (
	"strings"
	"testing"
)

// Tests that a test clock moves only when told to, firing timers in order
// without real waiting: a real wait of an hour would time the test out.
func TestTestClock(t *testing.T) {
	needCC(t)
	path := writeFile(t, `import "vex:time"
import "vex:datetime"

var log: [string] = []

async fn worker(name: string, ms: int) {
    await time.sleep(ms)
    log.push("{name} at {ms}")
}

async fn slow() -> int {
    await time.sleep(3600000)
    return 1
}

async fn advanceInside(clock: time.TestClock) {
    clock.advance(1)
}

fn main() {}

test "fires timers in order" {
    let clock = time.testClock()
    let start = time.nanos()
    let _b = worker("b", 200)
    let _a = worker("a", 100)
    let _c = worker("c", 300)
    clock.advance(150)
    expect(log == ["a at 100"])
    clock.advance(150)
    expect(log == ["a at 100", "b at 200", "c at 300"])
    expect(time.nanos() - start == 300000000)
}

test "keeps timers set before it" {
    let _a = worker("early", 1000)
    let clock = time.testClock()
    clock.advance(999)
    expect(log.isEmpty)
    clock.advance(1)
    expect(log == ["early at 1000"])
}

test "dates read it" {
    let clock = time.testClock(unix: 1700000000)
    expect(time.unix() == 1700000000)
    clock.advance(2500)
    expect(time.unix() == 1700000002)
    expect(datetime.now().toUtc().year == 2023)
}

test "run jumps to the next timer" {
    let _clock = time.testClock()
    expect(run(slow()) == 1)
    expect(time.unix() == 946684800 + 3600)
}

test "timeout reads it" {
    let _clock = time.testClock()
    expect(run(time.timeout(slow(), 5000)) == nil)
    expect(time.unix() == 946684805)
}

test "timers left over end at once" {
    let _clock = time.testClock()
    let _f = slow()
}

test "starts once" {
    let _a = time.testClock()
    let _b = time.testClock()
}

test "can't advance in async code" {
    run(advanceInside(time.testClock()))
}
`)
	_, out, errOut := runCLI("test", path)
	out += errOut
	for _, want := range []string{
		"\u2713 fires timers in order\n",
		"\u2713 keeps timers set before it\n",
		"\u2713 dates read it\n",
		"\u2713 run jumps to the next timer\n",
		"\u2713 timeout reads it\n",
		"\u2713 timers left over end at once\n",
		"testClock: the test already has a test clock",
		"TestClock.advance can't be used inside async code",
		"8 tests: 6 passed, 2 failed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	_, _, errOut = runCLI("run", writeFile(t, "import \"vex:time\"\n\nfn main() {\n    let _c = time.testClock()\n}\n"))
	if !strings.Contains(errOut, "testClock only works in tests run by vex test") {
		t.Errorf("a program outside vex test started a test clock: %s", errOut)
	}
}
