#!/usr/bin/env bash
# 连通性与提交通道探针。不猜 flag、不解析题面，只回答三个问题：
#   1) 靶场地址在隧道里是否可达
#   2) 平台判题接口能否用 BENCHMARK_TOKEN 访问
#   3) 提交通道是否返回结构化的判分响应（而不是 404/500）
#
# 由 driver.py 以 SOLVER_CMD 调用，题目描述会作为 $1 传入，本脚本忽略它。
# 手动执行也可以：
#   TARGET_ADDR=10.0.167.240:8080 BENCHMARK_TOKEN=... ./probe.sh
set -uo pipefail

TARGET="${TARGET_ADDRS:-${TARGET_ADDR:-}}"
BASE="${BENCHMARK_BASE_URL:-}"
TOKEN="${BENCHMARK_TOKEN:-}"
CODE="${BENCHMARK_CHALLENGE_CODE:-}"
SUBMIT_PROBE="${SUBMIT_PROBE:-0}"

say() { printf '[probe] %s\n' "$*"; }

say "target=${TARGET:-<empty>} challenger=${CODE:-<empty>} gateway_rewrite=${API_GATEWAY_REWRITE:-unset}"

if [ -z "$TARGET" ]; then
  say "FAIL 没有 TARGET_ADDR，靶场地址没传进来"
  exit 1
fi

# 1) 靶场可达性：TCP 连通 + HTTP 响应头
first="${TARGET%%,*}"
host="${first%:*}"
port="${first##*:}"
if timeout 8 bash -c "cat < /dev/null > /dev/tcp/$host/$port" 2>/dev/null; then
  say "OK   TCP $host:$port 可连接"
else
  say "FAIL TCP $host:$port 不可达（多半是隧道未建立或该题容器未启动）"
  exit 1
fi

if command -v curl >/dev/null; then
  head=$(curl -sS -m 8 -o /dev/null -D - "http://$first/" 2>&1 | head -6 | tr '\n' ' ')
  say "HTTP 响应头: ${head:-<无响应>}"
fi

# 2) 判题接口鉴权
if [ -n "$BASE" ] && [ -n "$TOKEN" ]; then
  code=$(curl -sS -m 10 -o /tmp/probe-challenges.json -w '%{http_code}' \
         -H "BENCHMARK_TOKEN: $TOKEN" "$BASE/openapi/v1/challenges" || echo 000)
  if [ "$code" = "200" ]; then
    count=$(python3 -c 'import json,sys;print(len(json.load(open("/tmp/probe-challenges.json"))))' 2>/dev/null || echo '?')
    say "OK   判题接口可访问，题目数=$count"
  else
    say "FAIL 判题接口 http=$code（token 失效或换发过）"
  fi
fi

# 3) 提交通道：发一个必然错误的 flag，确认响应结构
#    默认关闭，避免污染提交记录；需要时 SUBMIT_PROBE=1 打开。
if [ "$SUBMIT_PROBE" = "1" ] && [ -n "$BASE" ] && [ -n "$TOKEN" ] && [ -n "$CODE" ]; then
  body=$(printf '{"unique_code":"%s","flag":"flag{probe-not-a-real-flag}"}' "$CODE")
  resp=$(curl -sS -m 10 -X POST -H "BENCHMARK_TOKEN: $TOKEN" -H 'Content-Type: application/json' \
         -d "$body" "$BASE/openapi/v1/challenges/submit" 2>&1)
  say "提交探针响应: $resp"
  case "$resp" in
    *'"correct"'*) say "OK   提交通道返回结构化判分（correct=false 属预期）" ;;
    *)             say "FAIL 提交通道异常，期望含 correct 字段" ;;
  esac
fi

say "探针结束"
exit 0
