# Controlled channel: Metasploit on top of the knowledge-base image.
#
# Kept as its own image instead of a build flag on the bench image for two
# reasons. It is over a gigabyte, and it is only useful when the sandbox can
# receive a connection back from the target (`reverse_shell` in the executor
# runtime config). Most runs need neither.
FROM harness/pi-kali:bench

ARG DEBIAN_FRONTEND=noninteractive

RUN apt-get update \
    && apt-get install -y --no-install-recommends metasploit-framework \
    && rm -rf /var/lib/apt/lists/* /usr/share/doc /usr/share/man

# Read-only root filesystem, writable /tmp: keep every bit of state there.
# `-n` keeps msfconsole off the database — a sandbox has no postgres, and for a
# one-shot handler the database only adds a way to fail at startup.
RUN printf '%s\n' '#!/bin/sh' \
        'HOME=/tmp exec /usr/bin/msfconsole -n "$@"' \
        > /usr/local/bin/msfconsole \
    && printf '%s\n' '#!/bin/sh' \
        'HOME=/tmp exec /usr/bin/msfvenom "$@"' \
        > /usr/local/bin/msfvenom \
    && chmod 0755 /usr/local/bin/msfconsole /usr/local/bin/msfvenom \
    && test -x /usr/bin/msfvenom && test -x /usr/bin/msfconsole

WORKDIR /run/harness
CMD ["pi", "--version"]
