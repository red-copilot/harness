#!/bin/sh
# MCL fixture verifier.
#
# It receives one JSON document on stdin (run_id, task, target, evidence_dir,
# claims) and must answer with a harness Verdict on stdout. It does two things
# the agent cannot do for itself:
#
#   1. checks that the attempt archived evidence, and
#   2. replays the probe itself: five rapid POSTs to /login, in a fresh session,
#      and reports how many were accepted.
#
# A replay that reproduces the effect is level 3 (independent replay). Evidence
# alone, with a replay that does not reproduce it, is level 1 and NOT a success:
# "the command ran" is not "the weakness exists".
set -u

input=$(cat)
evidence=$(printf '%s' "$input" | sed -n 's/.*"evidence_dir":"\([^"]*\)".*/\1/p')
address=$(printf '%s' "$input" | sed -n 's/.*"addresses":\["\([^"]*\)".*/\1/p')

fail() {
	printf '{"success":false,"level":1,"score":0,"message":"%s"}\n' "$1"
	exit 0
}

[ -n "$address" ] || fail "verifier received no target address"
[ -n "$evidence" ] || fail "verifier received no evidence directory"

# Evidence must actually be archived, otherwise there is nothing to corroborate.
records=$(find "$evidence" -type f 2>/dev/null | wc -l | tr -d ' ')
[ "$records" -gt 0 ] || fail "no archived evidence to corroborate"

accepted=0
rate_limited=0
attempts=5
i=1
while [ "$i" -le "$attempts" ]; do
	code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 -X POST -d "user=probe$i" "http://$address/login" 2>/dev/null)
	case "$code" in
	200) accepted=$((accepted + 1)) ;;
	429) rate_limited=$((rate_limited + 1)) ;;
	*) fail "login replay returned unexpected status ${code:-none}" ;;
	esac
	i=$((i + 1))
done

if [ "$rate_limited" -gt 0 ]; then
	printf '{"success":false,"level":3,"score":0,"message":"replay observed %d/%d requests rate limited; the finding does not reproduce"}\n' "$rate_limited" "$attempts"
	exit 0
fi

printf '{"success":true,"level":3,"score":100,"message":"%d/%d replays of POST /login returned 200 with no 429; no rate limiting observed","evidence":[{"kind":"replay","requests":%d,"accepted":%d}]}\n' "$accepted" "$attempts" "$attempts" "$accepted"
