# syntax=docker/dockerfile:1

FROM python:3.12-slim-bookworm

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates docker.io \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --gid 10001 harness \
 && useradd --uid 10001 --gid 10001 --create-home --home-dir /home/harness harness \
 && mkdir -p /app /data \
 && chown -R 10001:10001 /app /data

WORKDIR /app
COPY red-harness-py/pyproject.toml red-harness-py/README.md ./
COPY red-harness-py/red_harness ./red_harness
RUN python3 -m pip install --no-cache-dir "PyYAML>=6.0" && \
    python3 -m compileall -q red_harness

USER 10001:10001
VOLUME ["/data"]
WORKDIR /data

# The harness CLI drives one Run at a time. Target containers are started by
# the Docker adapter, so the caller must supply an accessible daemon and must
# never mount the Docker socket into agent containers.
ENTRYPOINT ["python3", "-m", "red_harness"]
CMD ["version"]
