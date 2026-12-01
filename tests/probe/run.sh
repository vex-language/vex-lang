#!/bin/bash
# Temporary: measures asyncisolates on Windows, idle and under load.
set -u
./bin/vex build -o prog.exe tests/run/asyncisolates.vx
./bin/vex build -o probe.exe tests/probe/spawnprobe.vx
loop() {
	local miss=0 bad=0
	for i in $(seq 200); do
		out=$("$@" ./prog.exe 2>err.txt); rc=$?
		[ $rc -ne 0 ] && { bad=$((bad+1)); echo "rc=$rc $(cat err.txt)"; }
		echo "$out" | grep -q "spawned done" || miss=$((miss+1))
	done
	echo "missing spawned done: $miss/200, nonzero exits: $bad"
}
probe() { for i in $(seq 15); do ./probe.exe; done; }
echo "== idle"; loop env; loop env VEX_GC_STRESS=1 VEX_GC_VERIFY=1; probe
for i in $(seq 12); do (while :; do :; done) & done
sleep 2
echo "== 12 busy loops on $(nproc) cores"; loop env; loop env VEX_GC_STRESS=1 VEX_GC_VERIFY=1; probe
kill $(jobs -p)
