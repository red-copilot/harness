# Executor image with Playwright and Nuclei

Derived from `harness/pi-kali:local`, this image adds:

- `playwright` 1.49.1 with a Chromium build at `/opt/ms-playwright`
- `nuclei` 3.11.1 with the official template set at `/opt/nuclei-templates`

The harness runs agents with a read-only root filesystem and a writable
`/tmp` tmpfs. Both CLIs are wrapped so their config/state lands in `/tmp`:

```bash
HOME=/tmp playwright screenshot --browser chromium http://target/ /workspace/page.png
HOME=/tmp nuclei -u http://target/ -t /opt/nuclei-templates -silent
```

Build:

```bash
docker build --network host -t harness/pi-kali:bench sandbox/docker/pi-kali-bench
```

The `--network host` build flag is only needed where the default build network
cannot reach the npm registry.
