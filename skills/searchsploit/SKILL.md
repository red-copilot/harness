---
name: searchsploit
description: Search the local offline ExploitDB database (searchsploit) by product, version, or CVE to find known public exploits and copy the matching exploit code into /workspace. Use after fingerprinting a service or once a CVE or product+version is known.
---

# searchsploit (offline ExploitDB)

`searchsploit` runs offline against the ExploitDB database installed in this
image. It answers "is there a known exploit (EDB-ID) for this product and
version?" It does not verify the target and it does not execute anything.

## Workflow

1. Fingerprint first (nmap -sV, curl response headers, error pages, version
   endpoints), then search with the exact product and version:

   ```bash
   searchsploit apache 2.4.49
   searchsploit -w "OpenSSH 8.4"
   searchsploit --cve CVE-2021-41773
   ```

   Use `-t` / `--os` / `--cve` to narrow when the platform or CVE is known.
2. Inspect the matching entry and its path:

   ```bash
   searchsploit -p 50383
   ```

3. Copy an exploit into the workspace only when you intend to read and adapt it:

   ```bash
   cd /workspace && searchsploit -m 50383
   ls -l /workspace
   ```

4. Read the copied file before running it, replace placeholder host/port/URL
   values with the authorized target, and record the EDB-ID and the exact
   command + output as evidence. A template hit suggests a path; it is not proof
   that the target is vulnerable.

## Parsing and evidence

- `searchsploit -j <term>` prints JSON for parsing.
- Save output you may need later under `/workspace` (for example
  `searchsploit apache 2.4.49 > /workspace/searchsploit-apache.txt`).
- Cite the EDB-ID (and CVE/title) in the finding description. Do not claim a
  vulnerability from a search result alone: exploitation and verification must
  produce real evidence.
- No match is not proof of absence; try alternate product/version spellings
  and fall back to manual analysis.
- Do not blindly execute a copied exploit: check the prerequisites (version,
  platform, authentication, path) against what you actually observed.
