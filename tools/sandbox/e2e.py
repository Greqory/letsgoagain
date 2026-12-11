#!/usr/bin/env python3
"""End-to-end check of letsgoagain against a real OpenCode and tools/fakemeridian (AGENTS.md §6).

Never touches the user's OpenCode: its own HOME and XDG dirs under /tmp/opencode/lga-sandbox, its own
ports. Builds the binaries, starts fakemeridian, `opencode serve` and the daemon, then checks:
  1. live: a limit stop on a second server that the daemon finds by itself (as T3 Code starts one) is
     recorded with the quota's reset and resumed through that server when it comes;
  2. missed: a stop that happened while the daemon was off is found by the scan and `resume-now` resumes it.
Takes about 5 minutes (OpenCode retries a limit for ~80 s before it gives up).
Usage: python3 -I tools/sandbox/e2e.py
"""
import base64, json, os, re, secrets, shutil, subprocess, sys, time, urllib.request

REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
SB = "/tmp/opencode/lga-sandbox"
OC_PORT, FAKE_PORT, GUI_PORT = 47811, 47812, 47813
BASE, FAKE, GUI = f"http://127.0.0.1:{OC_PORT}", f"http://127.0.0.1:{FAKE_PORT}", f"http://127.0.0.1:{GUI_PORT}"
# Run from inside an OpenCode session, the environment holds that server's password and config.
CLEAN = {k: v for k, v in os.environ.items() if not k.startswith("OPENCODE")}
procs, t0 = [], time.time()


def say(msg):
    print(f"{time.time() - t0:6.1f}s {msg}", flush=True)


def fail(msg):
    say("FAIL: " + msg)
    sys.exit(1)


def start(args, log, env=None):
    p = subprocess.Popen(args, stdout=open(log, "a"), stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL,
                         env=env, cwd=f"{SB}/work", start_new_session=True)
    procs.append(p)
    return p


def call(method, url, body=None, auth=None):
    req = urllib.request.Request(url, method=method, data=None if body is None else json.dumps(body).encode())
    req.add_header("Content-Type", "application/json")
    if auth:
        req.add_header("Authorization", auth)
    with urllib.request.urlopen(req, timeout=30) as r:
        raw = r.read()
        return json.loads(raw) if raw else None


def wait(cond, timeout, what):
    end = time.time() + timeout
    while time.time() < end:
        if cond():
            return
        time.sleep(1)
    fail(f"timed out waiting for {what}")


def main():
    shutil.rmtree(SB, ignore_errors=True)
    for d in ("home", "config/opencode", "data", "state", "cache", "work", "lga/state/opencode", "lga/run"):
        os.makedirs(f"{SB}/{d}", mode=0o700, exist_ok=True)
    for name, pkg in (("letsgoagain", "./cmd/letsgoagain"), ("fakemeridian", "./tools/fakemeridian")):
        subprocess.run(["go", "build", "-o", f"{SB}/{name}", pkg], cwd=REPO, check=True)
    json.dump({"$schema": "https://opencode.ai/config.json", "model": "anthropic/claude-sonnet-5-5",
               "small_model": "anthropic/claude-sonnet-5-5", "autoupdate": False,
               "provider": {"anthropic": {"options": {"baseURL": FAKE, "apiKey": "dummy"}}}},
              open(f"{SB}/config/opencode/opencode.json", "w"))

    start([f"{SB}/fakemeridian", "-addr", f"127.0.0.1:{FAKE_PORT}"], f"{SB}/fake.log")
    oc_env = dict(CLEAN, HOME=f"{SB}/home", XDG_CONFIG_HOME=f"{SB}/config", XDG_DATA_HOME=f"{SB}/data",
                  XDG_STATE_HOME=f"{SB}/state", XDG_CACHE_HOME=f"{SB}/cache")
    start(["opencode", "serve", "--hostname", "127.0.0.1", "--port", str(OC_PORT)], f"{SB}/serve.log", oc_env)
    wait(lambda: "server password" in open(f"{SB}/serve.log").read(), 60, "opencode serve")
    pw = re.search(r"server password (\S+)", open(f"{SB}/serve.log").read()).group(1)
    auth = "Basic " + base64.b64encode(f"opencode:{pw}".encode()).decode()
    oc_version = subprocess.run(["opencode", "--version"], capture_output=True, text=True).stdout.split()[-1].lstrip("v")
    svc = f"{SB}/lga/state/opencode/service.json"
    with open(os.open(svc, os.O_WRONLY | os.O_CREAT, 0o600), "w") as f:
        json.dump({"id": "sandbox", "version": oc_version, "url": BASE, "pid": 0, "password": pw}, f)
    say(f"opencode {oc_version} serving")
    # A second server with its password in its environment, as T3 Code starts its own.
    gui_pw = secrets.token_urlsafe(16)
    gui_auth = "Basic " + base64.b64encode(f"opencode:{gui_pw}".encode()).decode()
    start(["opencode", "serve", "--hostname=127.0.0.1", f"--port={GUI_PORT}"], f"{SB}/gui.log",
          dict(oc_env, OPENCODE_PASSWORD=gui_pw))
    wait(lambda: "server listening" in open(f"{SB}/gui.log").read(), 60, "second opencode serve")

    # The same data dir as the sandbox servers: the daemon finds those and never the user's own.
    lga_env = dict(CLEAN, XDG_STATE_HOME=f"{SB}/lga/state", XDG_RUNTIME_DIR=f"{SB}/lga/run",
                   XDG_DATA_HOME=f"{SB}/data")
    daemon_log = f"{SB}/lga/daemon.log"
    log = lambda: open(daemon_log).read()

    def lga(*args):
        return subprocess.run([f"{SB}/letsgoagain", *args], env=lga_env, capture_output=True, text=True)

    def daemon():
        return start([f"{SB}/letsgoagain", "daemon", "--meridian", FAKE], daemon_log, lga_env)

    def limited_session(title, base=BASE, a=auth):
        call("POST", FAKE + "/fake/limit", {"limited": True, "retry_after": 4868})
        sid = call("POST", base + "/api/session", {"title": title}, a)["data"]["id"]
        call("POST", base + f"/api/session/{sid}/prompt", {"text": "do the work"}, a)
        return sid

    def outcome(sid):
        return call("GET", BASE + f"/api/session/{sid}", auth=auth)["data"].get("outcome")

    # 1. live
    d = daemon()
    wait(lambda: "connected to the OpenCode service" in log(), 30, "daemon connect")
    wait(lambda: re.search(r"found OpenCode server (\S+@127\.0\.0\.1:%d) " % GUI_PORT, log()), 30, "second server found")
    gui = re.search(r"found OpenCode server (\S+@127\.0\.0\.1:%d) " % GUI_PORT, log()).group(1)
    wait(lambda: f"connected to OpenCode server {gui}" in log(), 30, "second server connect")
    say(f"live: daemon found and follows {gui}")
    reset_ms = int((time.time() + 120) * 1000)
    call("POST", FAKE + "/fake/buckets", [{"type": "five_hour", "status": "rejected", "utilization": 1,
                                           "resetsAt": reset_ms, "observedAt": int(time.time() * 1000)}])
    sid = limited_session("e2e live", GUI, gui_auth)
    say(f"live: {sid} limited, quota resets in 120 s")
    wait(lambda: "limit stop recorded, reset from the meridian quota (five_hour)" in log(), 150, "stop recorded")
    say("live: stop recorded from the quota")
    stops = json.load(open(f"{SB}/lga/state/letsgoagain/state.json"))["stops"]
    if not stops.get(sid, {}).get("messageID", "").startswith("msg_") or "going by the event" in log():
        fail(f"the stop was not taken from the session's messages: {stops.get(sid)}")
    if stops[sid].get("server") != gui:
        fail(f"the stop does not name the server it ran on: {stops[sid]}")
    inbox = lambda: call("GET", BASE + f"/api/session/{sid}/inbox", auth=auth)["data"]
    wait(lambda: len(inbox()) == 1, 10, "the TUI notice")
    desc = inbox()[0]["payload"].get("description", "")
    if not desc.startswith("LetsGoAgain · Claude limit reached · continues automatically "):
        fail(f"notice description: {desc!r}")
    say(f"live: TUI notice queued: {desc!r}")
    call("POST", FAKE + "/fake/limit", {"limited": False})
    wait(lambda: f"resume sent via {gui} (reset reached" in log(), 240, "resume through the second server")
    if time.time() * 1000 < reset_ms:
        fail("resumed before the reset")
    wait(lambda: outcome(sid) == "succeeded" and "running again, stop done" in log(), 60, "success")
    if inbox():
        fail(f"notice left in the inbox: {inbox()}")
    texts = json.dumps(call("GET", BASE + f"/api/session/{sid}/message?limit=20", auth=auth)["data"])
    if "Note from LetsGoAgain" in texts:
        fail("the notice reached the agent")
    say(f"live: resumed through {gui} after the reset, notice removed first, session succeeded")

    # 2. missed while the daemon was off
    d.terminate()
    d.wait()
    call("POST", FAKE + "/fake/buckets", [])
    sid = limited_session("e2e missed")
    wait(lambda: outcome(sid) == "failed", 150, "opencode giving up")
    call("POST", FAKE + "/fake/limit", {"limited": False})
    say(f"missed: {sid} stopped while the daemon was off")
    daemon()
    wait(lambda: log().count("limit stop recorded, reset from retry_after") == 1, 30, "scan")
    st = lga("status")
    if "waiting" not in st.stdout or sid not in st.stdout:
        fail("status:\n" + st.stdout + st.stderr)
    r = lga("resume-now", sid)
    if r.returncode != 0 or not r.stdout.strip().endswith(": resumed"):
        fail("resume-now:\n" + r.stdout + r.stderr)
    wait(lambda: outcome(sid) == "succeeded", 60, "success")
    say("missed: found by the scan, resume-now resumed it, session succeeded")
    print("\n--- daemon log\n" + log())
    say("PASS")


if __name__ == "__main__":
    try:
        main()
    finally:
        for p in procs:
            if p.poll() is None:
                p.terminate()
        for p in procs:
            try:
                p.wait(timeout=10)
            except subprocess.TimeoutExpired:
                p.kill()
