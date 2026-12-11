# LetsGoAgain

**Your OpenCode agents hit the Claude usage limit at 3 am. LetsGoAgain wakes them up the minute it resets.**

You start a few agents before bed. Somewhere in the night the Claude Max 5-hour limit runs out, every
session stops, and in the morning you find them all waiting for you. LetsGoAgain fixes that:

```
02:51  "refactor the parser": limit stop recorded, reset from the meridian quota (five_hour) at Sat 03:30
03:08  "task queue":          limit stop recorded, reset from the meridian quota (five_hour) at Sat 03:31
03:31  "refactor the parser": resume sent (reset reached, attempt 1/5)
03:31  "task queue":          resume sent (reset reached, attempt 1/5)
03:31  "refactor the parser": running again, stop done
03:32  "task queue":          running again, stop done
```

When the limit resets, each stopped session gets one message, **"The Claude usage limit has reset.
Continue where you left off."**, and carries on. It's like typing it yourself, without the 3 am alarm.
(Your own wording: `letsgoagain daemon --message "…"`.)

## Is this for me?

LetsGoAgain is built for one setup and does that one well:

- **[OpenCode](https://opencode.ai) v2** (tested with 2.5.1). `opencode --version` must say 2.x: the
  plain installer still installs OpenCode 1; OpenCode 2 comes from
  `curl -fsSL https://opencode.ai/v2/install | bash`.
- **Claude Max through [meridian](https://github.com/rynfar/meridian)**, usually via the
  [`opencode-with-claude`](https://github.com/ianjwhite99/opencode-with-claude) plugin
- **Linux** with systemd (x86_64 or arm64)

Any terminal works: tmux, herdr, Zellij or a plain one. LetsGoAgain never touches the terminal; it talks
to OpenCode directly.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/Greqory/letsgoagain/main/install.sh | sh
```

This downloads the latest release, checks its checksum, puts `letsgoagain` in `~/.local/bin` and starts
it as a systemd user service. That's it: there is nothing to configure and nothing to restart in OpenCode.

Check that it's running:

```sh
letsgoagain status
```

<details>
<summary>Install options</summary>

Set these in front of `sh`, e.g. `curl -fsSL … | LETSGOAGAIN_DRY_RUN=1 sh`:

| Variable | Effect |
|---|---|
| `LETSGOAGAIN_DRY_RUN=1` | Watch only: record and log stops, never send anything. Good for a first night. |
| `LETSGOAGAIN_VERSION=v0.1.0` | Install a specific release instead of the latest. |
| `LETSGOAGAIN_INSTALL_DIR=DIR` | Put the binary somewhere other than `~/.local/bin`. |
| `LETSGOAGAIN_NO_SERVICE=1` | Only install the binary; start the service later with `letsgoagain install`. |

</details>

<details>
<summary>With Go, or from source</summary>

With Go 1.27 or newer:

```sh
go install github.com/Greqory/letsgoagain/cmd/letsgoagain@latest
letsgoagain install
```

From a clone:

```sh
git clone https://github.com/Greqory/letsgoagain && cd letsgoagain
go build -o ~/.local/bin/letsgoagain ./cmd/letsgoagain
letsgoagain install
```

</details>

## Use

Mostly you don't: start your agents and go to sleep. When you want to look:

| Command | What it does |
|---|---|
| `letsgoagain status` | The daemon, your Claude quota and its reset times, the sessions running right now ("listening"), and the stops: when each stopped, when it resumes, how many tries. Shows open stops and those of the last 24 hours; `--all` lists every one with full dates, `--12h` uses AM/PM. The first line says whether you are up to date or which command updates you; `--no-update-check` skips asking GitHub. |
| `letsgoagain doctor` | Checks everything it depends on: OpenCode, its event stream, meridian's quota, the service, the daemon. |
| `letsgoagain resume-now <session-id>` | Resume one stopped session right away. `--all` for every one. |
| `letsgoagain update` | Update to the latest release (checks first; `--check` only tells you). |
| `letsgoagain version` | Show the installed version. |

`status` looks like this:

```
letsgoagain v0.2.0 is up to date

daemon: running, connected to OpenCode 2.3.0

Quota
  5-hour        6%  resets Mon 13:19 (in 5h 03m)
  weekly        3%  resets Mon 23 Nov 07:00 (in 6d 23h)
  weekly Fable  0%  resets Mon 23 Nov 07:00 (in 6d 23h)

Listening: 2 running; one that hits the limit continues after the reset
  F017 coordination ses_e247ce17dffebrA8ySiDRsdp0P  running 1h 30m
  Fix the login bug ses_e1cc9fe73ffeL9N7gzHTno1Tv4  running 4m

Stops: open ones and the last 24 hours (--all shows the 4 older)
STATUS   SESSION                    STOPPED    NEXT                   FROM             RESUMES  NOTE
waiting  Refactor billing ses_e1f1…  Mon 07:00  Mon 09:21 (in 1h 21m)  quota five_hour  0/5
done     Nightly batch ses_e242…     Sun 23:02  -                      quota five_hour  1/5
```

When a newer release exists, the first line reads `Update available: v0.2.0 → v0.3.0, run: letsgoagain update`.

"Listening" is the proof that the daemon is watching: those sessions are running now, and if one of them
hits the limit, it is recorded and continued after the reset. Open stops are listed first, then closed ones, the
most recent first. Times use a 24-hour clock whatever your locale says; add `--12h` for AM/PM.

Everything it decides is written to `~/.local/state/letsgoagain/letsgoagain.log`, one line per decision:

```sh
tail -f ~/.local/state/letsgoagain/letsgoagain.log
```

### See it right in OpenCode

When a session stops at the limit, LetsGoAgain puts a line under it in the OpenCode TUI:

```
◈ LetsGoAgain · Claude limit reached · continues automatically Sat 03:31
```

So you know at a glance that it's taken care of, and when it goes on. If the reset time changes (say the
weekly limit turns out to be the one that's spent), the line changes with it. It's removed right before
the session continues, so your agent never sees it. If you don't want the line:
`letsgoagain install --no-notice`.

### Sessions in another app (T3 Code and similar)

Some apps start an OpenCode server of their own instead of using the shared service: T3 Code starts a
new one, on a new port with a new password, every time it starts. (All servers share one session
database, but each runs, and reports limit stops for, only its own sessions.)

Nothing to set up: LetsGoAgain finds these servers by itself. Every 30 seconds it looks for your
`opencode serve --port …` processes that were given their password in their environment (as T3 Code
does), follows them while they run and lets them go when they exit. Leave the app's own server setting
alone, so its own tools (T3 Code's built-in browser, for one) keep working. `status` lists the servers
it follows, named after the app that started them (`t3code@127.0.0.1:42379`), and a resume always goes
to the server that ran the session; if the app was restarted meanwhile, to the app's new server.
`--no-discover` (on `install` or `daemon`) turns this off.

A server it can't find this way (another machine, or one whose password isn't in its environment) can
be named explicitly. For example, a systemd unit that runs
`opencode serve --hostname 127.0.0.1 --port 4096` with `OPENCODE_SERVER_PASSWORD` set:

1. In the app, set the OpenCode server URL (`http://127.0.0.1:4096`) and that password.
2. Put the password in a file only you can read, and install the daemon with the server:

```sh
install -m 600 /dev/null ~/.config/letsgoagain/server-password   # create ~/.config/letsgoagain first
# write the password into it, then:
letsgoagain install --server http://127.0.0.1:4096 --server-password-file ~/.config/letsgoagain/server-password
```

The path must be absolute (use the full path if your shell doesn't expand `~`). `--server` can be given
several times, all with the same password file. `status` then lists the servers it follows, and `doctor` checks that each
one is connected. A resume always goes to the server that ran the session.

### Already at the limit? Queue tonight's work anyway

It's late, you just hit the limit, and you want the night's window for a big batch. You don't need to
schedule anything: **start the new session now**, with the full task as its first message, as usual.

1. OpenCode sends the task, meridian refuses it, OpenCode retries for about 80 seconds and gives up.
2. LetsGoAgain records that stop like any other, with the reset time from meridian.
3. A minute after the reset the session gets its resume message. Its first message is still your task,
   so the agent starts on it.

Sessions already stopped at the limit resume at the same reset, so they all share the new window.

Before you go to bed, give it two minutes and check:

```sh
letsgoagain status
```

The new session should show as `waiting`, with a reset from `quota five_hour`, and the session itself
shows the "continues automatically" line. You can close the terminal; the session lives on in OpenCode's
background service. Two things to know:

- If `status` says `seven_day`, the **weekly** limit is spent and the reset may be days away.
- Write the task so it runs without questions or permission prompts: a session waiting for your answer
  isn't at a limit and stays waiting.

## Update

```sh
letsgoagain update
```

It fetches the latest release, verifies the checksum, swaps the binary and restarts the service. Running
the install script again does the same.

## Uninstall

```sh
letsgoagain uninstall                  # stops and removes the service
rm ~/.local/bin/letsgoagain            # the binary
rm -rf ~/.local/state/letsgoagain      # its state and log
```

## How it works

1. **It listens.** OpenCode v2 runs all sessions in one background service. LetsGoAgain connects to it
   (address and password from `~/.local/state/opencode/service.json`) and follows its events.
2. **It notices a limit stop.** When the limit hits, OpenCode retries for about 80 seconds and then gives
   up with a rate-limit error. That's the signal. Subagents are covered through their main session.
3. **It works out when the limit resets**, in this order:
   - meridian's own quota (`/v1/usage/quota`): which window is used up and the exact reset time;
   - the `retry_after` in meridian's error;
   - if neither is known, it checks the quota again every 15 minutes (at most 5 hours).
4. **It waits**, checking the clock every 30 seconds, so a laptop that slept through the reset resumes
   as soon as it wakes.
5. **It resumes**, one minute after the reset (first removing its line from the TUI), but only if the
   session is exactly as the limit left it.
   If you already continued it yourself, LetsGoAgain stays out of the way.

If a resumed session runs into the limit again, it waits for the next reset. After 5 tries for the same
stop it gives up and shows that in `status`.

## What it never does

- It never sends a message before the limit has reset. It waits; it doesn't get around limits.
- It never approves permissions or answers questions for your agent. A session waiting for you stays
  waiting.
- It never reads your Claude credentials. The quota comes from meridian.
- It never types into your terminal.
- It never sends anything anywhere except to your own OpenCode service and meridian on `127.0.0.1`.
  `letsgoagain update` and `letsgoagain status` talk to GitHub, and only when you run them (`status`
  only asks for the newest version number; `--no-update-check` skips that).

## Troubleshooting

Start with `letsgoagain doctor`: one line per dependency, and a hint for each one that isn't fine.

```
ok    letsgoagain      v0.2.0 (/home/you/.local/bin/letsgoagain)
ok    OpenCode         http://127.0.0.1:49374, OpenCode 2.5.1 (tested: 2.5)
ok    event stream     subscribed
ok    meridian         meridian 1.79.0 (tested: 1.79); five_hour 51% (resets Sat 15:29); seven_day 65% (resets Mon 02:59)
ok    service          active
ok    daemon           answering, 0 open stops, 2 tracked
```

**A WARN says OpenCode or meridian is newer than the tested version.** LetsGoAgain relies on how they
report a limit; an update can change that. Most likely it still works. If a limit stop goes unnoticed,
please open an issue with the versions `doctor` shows. The daemon log notes the versions too, at every
change.

**`status` says the daemon is not running.** Look at `systemctl --user status letsgoagain` and the log.
`letsgoagain install` starts it again.

**The log says "OpenCode service unreachable".** OpenCode isn't running, or it's an OpenCode v1 without
the shared service. LetsGoAgain retries every 30 seconds by itself.

**Nothing happens after a limit.** Check the log for "limit stop recorded". If it's missing, the stop
didn't look like meridian's limit error; please open an issue with the log lines and your OpenCode and
meridian versions.

**It stops working when I log out.** systemd user services end with your session, and so does OpenCode.
Stay logged in overnight (a locked screen is fine; suspend pauses everything until wake-up).

## Development

```sh
tools/check.sh                    # gofmt, go vet, tests with -race, build
python3 -I tools/sandbox/e2e.py   # end to end against a real OpenCode and a fake meridian (~5 min)
```

The end-to-end run uses its own OpenCode in `/tmp/opencode/lga-sandbox` and never touches yours.
[`AGENTS.md`](AGENTS.md) holds the measured facts the design rests on and the project rules.

Releases: push a tag like `v0.1.0`; the release workflow tests, runs the end-to-end check against the
newest OpenCode, builds the Linux binaries and publishes them with `checksums.txt`. The same end-to-end
check runs every Monday against the newest OpenCode (the `canary` workflow), and by hand for any branch:
`gh workflow run canary --ref <branch>`.

## License

[MIT](LICENSE). Not affiliated with Anthropic, OpenCode or meridian.
