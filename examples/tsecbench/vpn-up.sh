#!/usr/bin/env bash
# 在宿主机自己的终端里跑（需要 sudo）。工作区的 shell 与宿主机共享网络命名空间，
# 所以隧道一旦建立，工作区里的 driver.py 立刻就能用，不需要任何端口转发或额外代理。
set -euo pipefail

CFG="${1:-}"
if [ -z "$CFG" ] || [ ! -f "$CFG" ]; then
  echo "用法: sudo ./vpn-up.sh /path/task_xxx_vpn_config.ovpn" >&2
  exit 2
fi

LOG=/tmp/tsecbench-ovpn.log
PID=/tmp/tsecbench-ovpn.pid

if ip link show tun0 >/dev/null 2>&1; then
  echo "tun0 已存在，跳过启动"
else
  sudo rm -f "$LOG" "$PID"
  sudo openvpn --config "$CFG" --daemon --log "$LOG" --writepid "$PID"
  for _ in $(seq 1 30); do
    ip link show tun0 >/dev/null 2>&1 && break
    sleep 1
  done
fi

if ! ip link show tun0 >/dev/null 2>&1; then
  echo "隧道未建立，最后 30 行日志：" >&2
  sudo tail -30 "$LOG" >&2 || true
  exit 1
fi

echo "--- tun0 ---"
ip -4 addr show tun0 | sed -n '2p'
echo "--- 经 tun0 的路由 ---"
ip route | grep tun0 || echo "(暂无：服务端未推送路由，属异常)"
echo
echo "隧道就绪。回到工作区执行：python3 driver.py --stage s0 --out runs"
