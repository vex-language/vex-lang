#!/bin/bash
# Temporary: checks asyncisolates under load and crash reports on Windows.
set -u
./bin/vex build -o prog.exe tests/run/asyncisolates.vx
./bin/vex build -o crash.exe tests/probe/crashprobe.vx
echo "== crash"
./crash.exe > out.txt 2> err.txt; echo "exit $?"; echo "stdout: $(cat out.txt)"; echo "stderr: $(cat err.txt)"
for i in $(seq 12); do (while :; do :; done) & done
sleep 2
miss=0 bad=0
for i in $(seq 100); do
	out=$(VEX_GC_STRESS=1 VEX_GC_VERIFY=1 ./prog.exe 2>err.txt); rc=$?
	[ $rc -ne 0 ] && { bad=$((bad+1)); echo "rc=$rc $(cat err.txt)"; }
	echo "$out" | grep -q "spawned done" || miss=$((miss+1))
done
echo "== 12 busy loops, GC stress: missing spawned done: $miss/100, nonzero exits: $bad"
kill $(jobs -p)
