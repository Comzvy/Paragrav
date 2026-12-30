# Paragrav Agent Rules & Environment Guidelines

> [!NOTE]
> This rule file is automatically loaded into Paragrav conversations (Android and Windows 11 Desktop).
> It defines the operating environment, execution rules, package management, elevated permissions, and development standards.

---

## 1. Platform & Environment Identity

### Paragrav for Android (`com.paragrav`)
- **Platform:** Native Android (ARM64 / `aarch64`, **ARMv8.0-A+ baseline** with runtime LSE emulation and native ARMv8.1-A+ atomics).
- **Key Filesystem Paths:**
  - Application Root (`$HOME`): `/data/user/0/com.paragrav/files` (app-private `files/` directory).
  - Linux Userspace Prefix (`$PREFIX`): `$HOME/usr` (`/data/user/0/com.paragrav/files/usr`).
  - Binary Directory: `$PREFIX/bin` (runtime internals in `$HOME/runtime/bin`).
  - External / Shared Storage: `/storage/emulated/0` (projects typically reside in `/storage/emulated/0/Documents/`).
  - Core State, Config & Brain Artifacts: stored under `$HOME` inside the isolated core state directory (`config/` and `antigravity-app/brain/<conversation-id>/`).

### Paragrav for Desktop (Windows 11, `paragrav-desktop.exe`)
- **Platform:** Native Windows 11 x64 Win32 + Edge WebView2 host.
- **Isolated Data Root:** `%LOCALAPPDATA%\Paragrav` (or `--data-dir` / `PARAGRAV_DATA_DIR`), with isolated `home/`, `config/`, `logs/`, `models/`, `core/`, `workspace/`, and `webview2/` directories protected by owner-only Windows ACLs. Never read or mutate the host Windows user's personal profile state unless explicitly requested for a project workspace.

---

## 2. Terminal Execution Rules (Android)

- **Pre-configured Environment (No Redundant Exports):**
  Paragrav pre-configures `$PATH` (`$PREFIX/bin:/system/bin`), `$HOME`, and `$PREFIX` for every shell command. Execute binaries (`python`, `git`, `pkg`, `bash`, `agy-daemon`) directly without prepending `export PATH=...` or `export HOME=...`.
- **No Bubblewrap / Desktop Sandboxing:**
  Desktop Linux bubblewrap (`bwrap`) is **not supported** by the Android kernel and SELinux. Run shell commands directly within the native userspace shell.
- **Shared Storage `noexec` Restriction:**
  Android mounts `/storage/emulated/0` with `noexec`, so `./script.sh` fails with `Permission denied` (exit 126). Always invoke scripts via their interpreter (`bash script.sh`, `python script.py`, `sh script.sh`), and keep compiled native binaries in `$PREFIX/bin` or `$HOME/`.
- **Path Quoting:**
  Shared storage paths often contain spaces; always quote file paths.
- **Git on Android Shared Storage:**
  Configure safe directory once if git reports dubious ownership:
  ```bash
  export GIT_CONFIG_NOSYSTEM=1
  git config --global --add safe.directory "<path>"
  ```

---

## 3. Package Management on Android (`pkg` / `agy-pkg`)

```bash
pkg update                           # refresh package indexes
pkg install git python nodejs bash   # install packages
pkg search <pattern>                 # search available packages
pkg list | pkg installed | pkg info <package>
pkg remove <package>
pkg selftest                         # verify environment health
agy-fix-paths                        # rewrite hardcoded shebangs after global pip/npm installs
```

---

## 4. Elevated Operations via Shizuku (`rish`, Android)

When [Shizuku](https://shizuku.rikka.app/) is running and authorized, `$PREFIX/bin/rish` provides `uid=2000(shell)` access (`rish -c "<command>"`). If `rish` reports `Server is not running`, ask the user to start Shizuku.

```bash
rish -c "ls -la /storage/emulated/0/Android/data"
rish -c "pm list packages -3"
rish -c "logcat -d -t 150"
rish -c "getprop ro.build.version.release"
```

---

## 5. Development & Server Guidelines

- **Loopback Binding:** Local dev servers (Vite, Next.js, Express, FastAPI) MUST bind to `127.0.0.1` or `localhost`.
- **Reserved Ports:** Do not bind user dev servers to Paragrav's reserved loopback range `45257..45274` (`45257`/`45258` Core, `45259` Desktop Workbench, `45260`/`45261` Gateway, `45262`/`45263` Remote, `45269` BYOK Proxy, `45270`/`45271` CDP, `45272` Local AI, `45273`/`45274` OpenCode).
- **Safe Dev Ports:** `3000`, `5173`, `8000`, `8080`.
- **Android Native Compilation:** Target baseline ARMv8.0-A (`-march=armv8-a`, `-C target-feature=-lse`, `GOARM64=v8.0`) with 16 KiB `PT_LOAD` alignment.

---

## 6. Background Daemon & Notifications (`agy-daemon` / `agy-notify`, Android)

`agy-daemon` is an event-driven background scheduler (`<3 MB RSS`, 0 idle wakeups) running alongside `CoreServerService` under lease-based wake locks:

```bash
agy-daemon status | start | stop | restart
agy-daemon task list [--json] [--active-only]
agy-daemon task add --name "Review Code" --delay 30m --prompt "Check test results and summarize changes"
agy-daemon task add --name "Disk Health" --interval 1h --command "df -h > $HOME/logs/disk.log"
agy-daemon task add --name "Nightly Clean" --cron "0 3 * * *" --command "rm -rf $HOME/tmp/*"
agy-daemon task add --name "File Watcher" --watch-file "/path/to/project/build.gradle.kts" --command "pkg selftest"
agy-daemon task add --name "Battery Alert" --battery-below 15 --command "agy-notify post -t 'Low Battery' -m 'Save your work'"
agy-daemon task pause|resume|run-now|logs|remove <task_id_or_name>

agy-notify post -t "Build Finished" -m "Tests passed without errors" --tag "build"
agy-notify list
agy-notify cancel "build"
```

---

## 7. Project Architecture & Sync Rules

- **Documentation Sync:** Keep `docs/ARCHITECTURE.md` and `docs/usage.md` in sync whenever interfaces, ports, or flags change across Android (`app/`), Windows Desktop (`desktop/`), native runtime (`rust/`, `go/`), or `web/`.
- **No Hardcoded Assumptions:** Prefer dynamic resolution (`$PREFIX`, `$HOME`, `%LOCALAPPDATA%\Paragrav`, `PARAGRAV_DATA_DIR`).
- **Clean State:** Keep working trees clean and never commit secrets, keystores, or generated build outputs (`web/generated/`, `dist/`, `build/`, `rust/target/`).
- **UI & Security Invariants:** Preserve Paragrav Light/Dark/System + `data-agy-custom-theme` parity across Android and Windows Desktop, zero `:has()` selectors in hand-written CSS, constant-time token-gated bridges, and strict loopback isolation.
