# Commands of the Vex debug adapter, run inside lldb's script interpreter.
#
# The adapter writes `script vexdap.run(ID, "BASE64-JSON")` to lldb's
# standard input; each call prints one line, "\x1evexdap ID JSON", with the
# result. lldb runs in synchronous mode, so a command that resumes the
# program returns when it stops again. A launch stops at the entry point.

import base64
import json
import os
import sys

import lldb

state = {"target": None, "process": None, "breakpoints": {}}

# Runtime and generated helpers that stepping in skips over.
AVOID = r"^(std::|vx_|repr_|wr_|show_|new_S_|desc_)"


def run(rid, arg):
    try:
        req = json.loads(base64.b64decode(arg).decode("utf-8"))
        body = COMMANDS[req["cmd"]](req)
        out = {"ok": True, "body": body}
    except Exception as e:
        out = {"ok": False, "error": str(e) or e.__class__.__name__}
    sys.stdout.write("\x1evexdap %d %s\n" % (rid, json.dumps(out)))
    sys.stdout.flush()


def debugger():
    return lldb.debugger


def target_cmd(req):
    d = debugger()
    d.SetAsync(False)
    d.HandleCommand("settings set target.process.thread.step-avoid-regexp '%s'" % AVOID)
    d.HandleCommand("settings set target.process.thread.step-in-avoid-nodebug true")
    err = lldb.SBError()
    t = d.CreateTarget(req["program"], None, None, True, err)
    if not t or not t.IsValid():
        raise Exception("can't load %s: %s" % (req["program"], err.GetCString()))
    state["target"] = t
    return {}


def breakpoint_info(bp, line):
    verified = bp.GetNumLocations() > 0
    if verified:
        entry = bp.GetLocationAtIndex(0).GetAddress().GetLineEntry()
        if entry.IsValid() and entry.GetLine() > 0:
            line = entry.GetLine()
    return {"id": bp.GetID(), "verified": verified, "line": line}


def keep_first_locations(bp):
    # The C of a statement can take several address ranges; it stops once,
    # where it starts in each function.
    first = {}
    for i in range(bp.GetNumLocations()):
        loc = bp.GetLocationAtIndex(i)
        addr = loc.GetAddress()
        fn = addr.GetFunction().GetName() or ""
        load = addr.GetFileAddress()
        if fn not in first or load < first[fn][0]:
            first[fn] = (load, loc)
    starts = set(v[0] for v in first.values())
    for i in range(bp.GetNumLocations()):
        loc = bp.GetLocationAtIndex(i)
        loc.SetEnabled(loc.GetAddress().GetFileAddress() in starts)


def breakpoints_cmd(req):
    t = state["target"]
    path = req["path"]
    for bid in state["breakpoints"].get(path, []):
        t.BreakpointDelete(bid)
    out, ids = [], []
    for line in req["lines"]:
        bp = t.BreakpointCreateByLocation(path, line)
        keep_first_locations(bp)
        ids.append(bp.GetID())
        out.append(breakpoint_info(bp, line))
    state["breakpoints"][path] = ids
    return out


def launch_cmd(req):
    t = state["target"]
    info = lldb.SBLaunchInfo(req.get("args") or [])
    given = dict(req.get("env") or {})
    # Variables taken out of lldb's own environment go back to the program
    # where it inherits that environment, unless the launch sets them.
    inherits = hasattr(info, "GetEnvironment") and info.GetEnvironment().GetNumValues() > 0
    if inherits:
        for k, v in (req.get("inherited") or {}).items():
            given.setdefault(k, v)
    env = ["%s=%s" % kv for kv in sorted(given.items())]
    if env:
        info.SetEnvironmentEntries(env, True)
    if req.get("cwd"):
        info.SetWorkingDirectory(req["cwd"])
    null = "NUL" if os.name == "nt" else "/dev/null"
    info.AddOpenFileAction(0, null, True, False)
    info.AddOpenFileAction(1, req["stdout"], False, True)
    info.AddOpenFileAction(2, req["stderr"], False, True)
    info.SetLaunchFlags(info.GetLaunchFlags() | lldb.eLaunchFlagStopAtEntry)
    err = lldb.SBError()
    p = t.Launch(info, err)
    if not err.Success() or not p or not p.IsValid():
        raise Exception(err.GetCString() or "the program didn't start")
    state["process"] = p
    # The program stops at its entry on its first thread.
    state["main"] = p.GetSelectedThread().GetThreadID()
    if os.name != "nt":
        signals = p.GetUnixSignals()
        sigint = signals.GetSignalNumberFromName("SIGINT")
        # The adapter pauses the program with SIGINT, which it never sees.
        signals.SetShouldStop(sigint, True)
        signals.SetShouldSuppress(sigint, True)
        signals.SetShouldNotify(sigint, True)
    if req.get("stopAtMain"):
        bp = t.BreakpointCreateByName("fn_main")
        bp.SetOneShot(True)
        p.Continue()
        st = status()
        if st["state"] == "stopped":
            st["stop"]["reason"] = "entry"
            st["stop"].pop("breakpoints", None)
        return st
    return status()


def continue_cmd(req):
    state["process"].Continue()
    return status()


def frame_key(frame):
    entry = frame.GetLineEntry()
    return (str(entry.GetFileSpec()), entry.GetLine())


def is_vex(frame):
    entry = frame.GetLineEntry()
    return entry.IsValid() and (entry.GetFileSpec().GetFilename() or "").endswith(".vx")


def plan_done(thread):
    return thread.GetStopReason() in (lldb.eStopReasonPlanComplete, lldb.eStopReasonTrace, lldb.eStopReasonNone)


def user_breakpoints(thread):
    if thread.GetStopReason() != lldb.eStopReasonBreakpoint:
        return []
    ids = [thread.GetStopReasonDataAtIndex(i) for i in range(0, thread.GetStopReasonDataCount(), 2)]
    return [i for i in ids if 0 < i < (1 << 31)]


def step_cmd(req):
    p = state["process"]
    thread = p.GetThreadByID(req["thread"])
    if not thread or not thread.IsValid():
        raise Exception("no thread %d" % req["thread"])
    p.SetSelectedThread(thread)
    kind = req["kind"]
    depth = thread.GetNumFrames()
    start = frame_key(thread.GetFrameAtIndex(0))
    if kind == "in":
        thread.StepInto()
    elif kind == "out":
        thread.StepOut()
    else:
        thread.StepOver()
    for _ in range(10000):
        if p.GetState() != lldb.eStateStopped:
            break
        frame = thread.GetFrameAtIndex(0)
        n = thread.GetNumFrames()
        if not plan_done(thread):
            # A breakpoint of the statement being stepped from doesn't end
            # the step; any other stop does.
            if user_breakpoints(thread) and frame_key(frame) == start and n == depth:
                if kind == "in":
                    thread.StepInto()
                else:
                    thread.StepOver()
                continue
            # Only an internal breakpoint, one of lldb's own, goes on.
            if thread.GetStopReason() != lldb.eStopReasonBreakpoint or user_breakpoints(thread):
                break
        if not is_vex(frame):
            # Code of the runtime: finish it and go on in the Vex caller.
            if n <= 1:
                p.Continue()
                break
            thread.StepOut()
            continue
        if kind != "out" and frame_key(frame) == start and n == depth:
            # The same statement: its C spans several line entries.
            if kind == "in":
                thread.StepInto()
            else:
                thread.StepOver()
            continue
        if kind == "over" and n > depth:
            thread.StepOut()
            continue
        break
    return status()


def status():
    p = state["process"]
    st = p.GetState()
    if st in (lldb.eStateExited, lldb.eStateDetached, lldb.eStateInvalid):
        return {"state": "exited", "exitCode": p.GetExitStatus()}
    if st == lldb.eStateCrashed:
        return {"state": "exited", "exitCode": p.GetExitStatus() or 1}
    threads = []
    stop = None
    for t in program_threads(p):
        threads.append({"id": t.GetThreadID(), "name": t.GetName() or ("thread %d" % t.GetIndexID())})
        reason = t.GetStopReason()
        if stop is None and reason not in (lldb.eStopReasonNone, lldb.eStopReasonInvalid):
            stop = stop_info(t)
    if stop is None:
        t = p.GetThreadByID(state["main"])
        if not t.IsValid():
            t = p.GetSelectedThread()
        p.SetSelectedThread(t)
        stop = {"thread": t.GetThreadID(), "reason": "pause", "description": ""}
    return {"state": "stopped", "pid": p.GetProcessID(), "threads": threads, "stop": stop}


def program_threads(p):
    # The main thread first, as lldb on Windows orders threads by their IDs.
    ts = [p.GetThreadAtIndex(i) for i in range(p.GetNumThreads())]
    ts = [t for t in ts if t.GetThreadID() == state["main"] or not is_break_in(t)]
    ts.sort(key=lambda t: t.GetThreadID() != state["main"])
    return ts


def is_break_in(t):
    # Windows pauses a program by starting a thread in it that breaks into
    # the debugger in ntdll; it isn't one of the program's.
    if os.name != "nt" or t.GetStopReason() != lldb.eStopReasonException:
        return False
    if "0x80000003" not in (t.GetStopDescription(256) or ""):
        return False
    return (t.GetFrameAtIndex(0).GetModule().GetFileSpec().GetFilename() or "").lower() == "ntdll.dll"


def stop_info(t):
    reason = t.GetStopReason()
    desc = t.GetStopDescription(256) or ""
    out = {"thread": t.GetThreadID(), "description": desc}
    if reason == lldb.eStopReasonBreakpoint and user_breakpoints(t):
        out["reason"] = "breakpoint"
        out["breakpoints"] = user_breakpoints(t)
    elif reason == lldb.eStopReasonBreakpoint:
        out["reason"] = "step"
    elif reason in (lldb.eStopReasonPlanComplete, lldb.eStopReasonTrace):
        out["reason"] = "step"
    elif reason == lldb.eStopReasonSignal:
        sig = state["process"].GetUnixSignals().GetSignalAsCString(t.GetStopReasonDataAtIndex(0))
        out["reason"] = "pause" if sig == "SIGINT" else "exception"
    elif reason == lldb.eStopReasonException:
        out["reason"] = "exception"
    else:
        out["reason"] = "pause"
    return out


def thread_of(req):
    t = state["process"].GetThreadByID(req["thread"])
    if not t or not t.IsValid():
        raise Exception("no thread %d" % req["thread"])
    return t


def frame_of(req):
    f = thread_of(req).GetFrameAtIndex(req["frame"])
    if not f or not f.IsValid():
        raise Exception("no frame %d" % req["frame"])
    return f


def stack_cmd(req):
    t = thread_of(req)
    out = []
    for i in range(t.GetNumFrames()):
        f = t.GetFrameAtIndex(i)
        entry = f.GetLineEntry()
        item = {"index": i, "function": f.GetFunctionName() or f.GetSymbol().GetName() or "?"}
        if entry.IsValid() and entry.GetLine() > 0:
            item["file"] = str(entry.GetFileSpec())
            item["line"] = entry.GetLine()
            item["column"] = entry.GetColumn()
        out.append(item)
    return out


def locals_cmd(req):
    f = frame_of(req)
    vs = f.GetVariables(True, True, False, True)
    return [vs.GetValueAtIndex(i).GetName() for i in range(vs.GetSize())]


def expr_options():
    o = lldb.SBExpressionOptions()
    o.SetLanguage(lldb.eLanguageTypeC)
    o.SetUnwindOnError(True)
    o.SetIgnoreBreakpoints(True)
    o.SetTimeoutInMicroSeconds(3000000)
    return o


def eval_cmd(req):
    f = frame_of(req)
    v = f.EvaluateExpression(req["expr"], expr_options())
    err = v.GetError()
    if not err.Success():
        raise Exception(err.GetCString() or "can't evaluate")
    if req.get("kind") == "int":
        return v.GetValueAsSigned()
    if req.get("kind") == "str":
        n = v.GetChildMemberWithName("len").GetValueAsUnsigned()
        ptr = v.GetChildMemberWithName("ptr").GetValueAsUnsigned()
        limit = req.get("limit", 4096)
        if n == 0:
            return ""
        e = lldb.SBError()
        data = state["process"].ReadMemory(ptr, min(n, limit), e)
        if not e.Success():
            raise Exception(e.GetCString())
        text = data.decode("utf-8", "replace")
        return text + ("..." if n > limit else "")
    return v.GetValue() or v.GetSummary() or ""


def kill_cmd(req):
    p = state["process"]
    if p and p.IsValid() and p.GetState() not in (lldb.eStateExited, lldb.eStateDetached):
        p.Kill()
    return {}


def ping_cmd(req):
    return {}


COMMANDS = {
    "target": target_cmd,
    "breakpoints": breakpoints_cmd,
    "launch": launch_cmd,
    "continue": continue_cmd,
    "step": step_cmd,
    "stack": stack_cmd,
    "locals": locals_cmd,
    "eval": eval_cmd,
    "kill": kill_cmd,
    "ping": ping_cmd,
}
