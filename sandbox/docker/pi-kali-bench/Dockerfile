# Derived executor image: the proven Kali tool surface plus browser automation
# (Playwright/Chromium) and a vulnerability knowledge base (Nuclei templates).
#
# The harness runs this image with a read-only root filesystem and a writable
# /tmp tmpfs, so the CLI wrappers below move all per-run state under /tmp.
FROM harness/pi-kali:local

ARG DEBIAN_FRONTEND=noninteractive
ARG PLAYWRIGHT_VERSION=1.49.1
ENV PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright \
    NUCLEI_TEMPLATES=/opt/nuclei-templates

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        nuclei \
        chromium \
        fonts-liberation \
    && rm -rf /var/lib/apt/lists/*

# Playwright CLI + its Chromium build. `--with-deps` is intentionally not used;
# the runtime libraries are installed explicitly above.
RUN npm install -g "playwright@${PLAYWRIGHT_VERSION}" \
    && npx --yes "playwright@${PLAYWRIGHT_VERSION}" install chromium \
    && rm -rf /root/.npm

# Fetch the official template set once, at build time.
RUN HOME=/tmp nuclei -update-templates -update-template-dir "${NUCLEI_TEMPLATES}" \
    && chmod -R a+rX "${NUCLEI_TEMPLATES}"

# The sandbox mounts /tmp writable but keeps the root filesystem read-only.
# Wrap both CLIs so their config/state lands in /tmp.
RUN mv /usr/bin/nuclei /usr/bin/nuclei-bin \
    && printf '%s\n' '#!/bin/sh' 'HOME=/tmp exec /usr/bin/nuclei-bin "$@"' > /usr/local/bin/nuclei \
    && chmod 0755 /usr/local/bin/nuclei \
    && mv /usr/local/bin/playwright /usr/local/bin/playwright-bin \
    && printf '%s\n' '#!/bin/sh' 'HOME=/tmp PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright exec /usr/local/bin/playwright-bin "$@"' > /usr/local/bin/playwright \
    && chmod 0755 /usr/local/bin/playwright

WORKDIR /run/harness
CMD ["pi", "--version"]
