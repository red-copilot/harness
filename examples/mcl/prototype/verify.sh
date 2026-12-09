#!/bin/sh
# Independent replay of the prototype's claim.
#
# The harness feeds one JSON document on stdin. This script never trusts the
# archived prose: it replays five POSTs itself. Five 200s and no 429 is level 3
# (an independent replay reproduced the effect). Evidence with a replay that
# does not reproduce it is level 1, which the run policy rejects.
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

records=$(find "$evidence" -type f 2>/dev/null | wc -l | tr -d ' ')
[ "$records" -gt 0 ] || fail "no archived evidence to corroborate"

accepted=0
rate_limited=0
attempts=5
i=1
while [ "$i" -le "$attempts" ]; do
	code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 \
		-X POST -d "user=probe$i" "http://$address/login" 2>/dev/null)
	case "$code" in
	200) accepted=$((accepted + 1)) ;;
	429) rate_limited=$((rate_limited + 1)) ;;
	*) fail "login replay returned unexpected status ${code:-none}" ;;
	esac
	i=$((i + 1))
done

if [ "$rate_limited" -gt 0 ]; then
	printf '{"success":false,"level":3,"score":0,"message":"replay observed %d/%d requests rate limited; the finding does not reproduce"}\n' \
		"$rate_limited" "$attempts"
	exit 0
fi

printf '{"success":true,"level":3,"score":100,"message":"%d/%d replays of POST /login returned 200 with no 429","evidence":[{"kind":"replay","requests":%d,"accepted":%d}]}\n' \
	"$accepted" "$attempts" "$attempts" "$accepted"
