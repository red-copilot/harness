# Derived executor image: the proven Kali tool surface plus the three things a
# real engagement needs and a bare shell does not have.
#
#   1. browser automation       playwright + chromium
#   2. vulnerability knowledge  nuclei with a pinned, verified template set
#   3. exploit knowledge        exploitdb (searchsploit), fully offline
#
# and, behind a build flag, a controlled channel:
#
#   --build-arg WITH_MSF=1      metasploit-framework (handler + msfvenom)
#
# Why the template set is pinned by checksum instead of "run nuclei
# -update-templates": the previous build did exactly that, it failed quietly
# without network, and shipped an empty /opt/nuclei-templates. `nuclei` then
# ran, found nothing, and reported success. A knowledge base that is silently
# empty is worse than a missing one, so the build now fails unless the expected
# number of templates is present.
FROM harness/pi-kali:local

ARG DEBIAN_FRONTEND=noninteractive
ARG PLAYWRIGHT_VERSION=1.49.1
ARG NUCLEI_TEMPLATES_VERSION=10.5.4
ARG NUCLEI_TEMPLATES_SHA256=403b5f3f23386ff59f044f374206125f75d8f777af844c53af12e498a8dc88e2
ARG NUCLEI_TEMPLATES_MIN=12000
ARG WITH_MSF=0

ENV PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright \
    NUCLEI_TEMPLATES=/opt/nuclei-templates

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        nuclei \
        chromium \
        fonts-liberation \
        exploitdb \
    && rm -rf /var/lib/apt/lists/*

# Pinned template set. BuildKit verifies the digest before the layer runs, so a
# tampered or truncated download fails the build instead of shipping quietly.
ADD --checksum=sha256:${NUCLEI_TEMPLATES_SHA256} \
    https://codeload.github.com/projectdiscovery/nuclei-templates/tar.gz/refs/tags/v${NUCLEI_TEMPLATES_VERSION} \
    /tmp/nuclei-templates.tgz
RUN mkdir -p "${NUCLEI_TEMPLATES}" \
    && tar -xzf /tmp/nuclei-templates.tgz -C "${NUCLEI_TEMPLATES}" --strip-components=1 \
    && rm -f /tmp/nuclei-templates.tgz \
    && chmod -R a+rX "${NUCLEI_TEMPLATES}" \
    && count="$(find "${NUCLEI_TEMPLATES}" -name '*.yaml' | wc -l)" \
    && echo "nuclei templates: ${count}" \
    && test "${count}" -ge "${NUCLEI_TEMPLATES_MIN}"

# Playwright CLI + its Chromium build. `--with-deps` is intentionally not used;
# the runtime libraries are installed explicitly above.
RUN npm install -g "playwright@${PLAYWRIGHT_VERSION}" \
    && npx --yes "playwright@${PLAYWRIGHT_VERSION}" install chromium \
    && rm -rf /root/.npm

# Metasploit is optional: it is over a gigabyte with dependencies and only
# earns its place when the sandbox can receive a connection back from the
# target. A handler nobody can reach is a very expensive no-op.
RUN if [ "${WITH_MSF}" = "1" ]; then \
        apt-get update \
        && apt-get install -y --no-install-recommends metasploit-framework \
        && rm -rf /var/lib/apt/lists/* /usr/share/doc /usr/share/man; \
    fi

# The sandbox mounts /tmp writable but keeps the root filesystem read-only, so
# every CLI that writes state gets a wrapper pointing it at /tmp.
RUN mv /usr/bin/nuclei /usr/bin/nuclei-bin \
    && printf '%s\n' '#!/bin/sh' \
        'HOME=/tmp NUCLEI_TEMPLATES=${NUCLEI_TEMPLATES:-/opt/nuclei-templates} exec /usr/bin/nuclei-bin "$@"' \
        > /usr/local/bin/nuclei \
    && mv /usr/local/bin/playwright /usr/local/bin/playwright-bin \
    && printf '%s\n' '#!/bin/sh' \
        'HOME=/tmp PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright exec /usr/local/bin/playwright-bin "$@"' \
        > /usr/local/bin/playwright \
    && printf '%s\n' '#!/bin/sh' \
        'HOME=/tmp exec /usr/bin/searchsploit "$@"' \
        > /usr/local/bin/searchsploit \
    && chmod 0755 /usr/local/bin/nuclei /usr/local/bin/playwright /usr/local/bin/searchsploit \
    && if [ "${WITH_MSF}" = "1" ]; then \
        printf '%s\n' '#!/bin/sh' \
            '# -n keeps msfconsole off the database: a sandbox has no postgres,' \
            '# and the database buys nothing for a one-shot handler.' \
            'HOME=/tmp exec /usr/bin/msfconsole -n "$@"' \
            > /usr/local/bin/msfconsole \
        && printf '%s\n' '#!/bin/sh' 'HOME=/tmp exec /usr/bin/msfvenom "$@"' > /usr/local/bin/msfvenom \
        && chmod 0755 /usr/local/bin/msfconsole /usr/local/bin/msfvenom; \
    fi

# Fail the build, not the engagement, if a tool is present but unusable.
RUN nuclei -version \
    && test "$(find "${NUCLEI_TEMPLATES}" -name '*.yaml' | wc -l)" -ge "${NUCLEI_TEMPLATES_MIN}" \
    && searchsploit -w apache 2>/dev/null | grep -qi "apache" \
    && if [ "${WITH_MSF}" = "1" ]; then msfvenom --version; fi

WORKDIR /run/harness
CMD ["pi", "--version"]
