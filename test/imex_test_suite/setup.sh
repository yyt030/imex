#!/usr/bin/env bash
# 一键准备 MySQL 8.0 + OceanBase 双库测试环境（可重复执行，会重建测试库）
# 用法: bash setup.sh [--mysql-only]
set -euo pipefail
SUITE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091
source "$SUITE_DIR/config.sh"

SEED="$SUITE_DIR/assets/seed.sql"
OBJECTS="$SUITE_DIR/assets/objects.sql"
SKIP_OB=0
[ "${1:-}" = "--mysql-only" ] && SKIP_OB=1

my_cli=(mysql -h"$MY_HOST" -P"$MY_PORT" -u"$MY_USER" -p"$MY_PASS" --default-character-set=utf8mb4)
ob_cli=(mysql -h"$OB_HOST" -P"$OB_PORT" -u"$OB_USER" -p"$OB_PASS" --default-character-set=utf8mb4)

echo "=== 1/6 检查被测二进制 ==="
if [ ! -x "$IME" ]; then
  echo "ERROR: 未找到可执行文件 $IME（可设置环境变量 IME=/path/to/imex）" >&2
  exit 1
fi
"$IME" version | head -2

echo "=== 2/6 检查容器与连通性 ==="
if command -v docker >/dev/null 2>&1; then
  if ! docker ps --format '{{.Names}}' | grep -qx "$MYSQL_CONTAINER"; then
    echo "启动 MySQL 容器 $MYSQL_CONTAINER ..."
    docker start "$MYSQL_CONTAINER" >/dev/null 2>&1 || true
  fi
  if [ "$SKIP_OB" -eq 0 ] && ! docker ps --format '{{.Names}}' | grep -qx imex-ob; then
    echo "启动 OB 容器 imex-ob ..."
    docker start imex-ob >/dev/null 2>&1 || true
  fi
fi

for i in $(seq 1 12); do
  if "${my_cli[@]}" -N -e "select 1" >/dev/null 2>&1; then break; fi
  sleep 2
done
if ! "${my_cli[@]}" -N -e "select 1" >/dev/null 2>&1; then
  echo "ERROR: MySQL 不可达 ($MY_HOST:$MY_PORT)" >&2; exit 1
fi
echo "MySQL ready: $("${my_cli[@]}" -N -e 'select version()' 2>/dev/null)"

if [ "$SKIP_OB" -eq 0 ]; then
  # OB 集群配置写死 172.17.0.2；容器重启后 IP 漂移或 observer 未起时自动修复
  if command -v docker >/dev/null 2>&1 && docker ps --format '{{.Names}}' | grep -qx imex-ob; then
    cur_ip=$(docker inspect -f '{{.NetworkSettings.IPAddress}}' imex-ob 2>/dev/null || true)
    has_alias=$(docker exec imex-ob ip addr show eth0 2>/dev/null | grep -c '172.17.0.2/16' || true)
    has_obs=$(docker exec imex-ob pgrep -x observer 2>/dev/null | wc -l || true)
    if [ -n "$cur_ip" ] && [ "$cur_ip" != "172.17.0.2" ] && [ "$has_alias" -eq 0 ]; then
      echo "检测到 OB IP 漂移 ($cur_ip)，补回 172.17.0.2 别名 ..."
      docker exec --privileged imex-ob ip addr add 172.17.0.2/16 dev eth0 >/dev/null 2>&1 || true
    fi
    if [ "$has_obs" -eq 0 ]; then
      echo "observer 未运行，后台拉起 obd cluster（日志: $WORK/obd_start.log）..."
      (docker exec imex-ob bash -c 'source /root/boot/env.sh; obd cluster start obcluster' > "$WORK/obd_start.log" 2>&1) &
    fi
  fi

  # OB 若为空密码则自动设置密码，保证与 OB_PASS 一致
  for i in $(seq 1 10); do
    if mysql -h"$OB_HOST" -P"$OB_PORT" -u"$OB_USER" -N -e "select 1" >/dev/null 2>&1; then break; fi
    sleep 3
  done
  if mysql -h"$OB_HOST" -P"$OB_PORT" -u"$OB_USER" -N -e "select 1" >/dev/null 2>&1; then
    echo "OB 当前为空密码，设置 ${OB_USER} 密码为 ${OB_PASS} ..."
    mysql -h"$OB_HOST" -P"$OB_PORT" -u"$OB_USER" -e "ALTER USER 'root'@'%' IDENTIFIED BY '${OB_PASS}';" >/dev/null 2>&1
  fi
  for i in $(seq 1 60); do
    if "${ob_cli[@]}" -N -e "select 1" >/dev/null 2>&1; then break; fi
    sleep 3
  done
  if ! "${ob_cli[@]}" -N -e "select 1" >/dev/null 2>&1; then
    echo "ERROR: OceanBase 不可达 ($OB_HOST:$OB_PORT，用户 $OB_USER)" >&2
    echo "提示: 若容器重启后 IP 漂移（配置写死 172.17.0.2），需先补齐 IP 别名:" >&2
    echo "  docker exec --privileged imex-ob ip addr add 172.17.0.2/16 dev eth0" >&2
    echo "  docker exec imex-ob bash -c 'source /root/boot/env.sh; obd cluster start obcluster'" >&2
    exit 1
  fi
  echo "OB ready: $("${ob_cli[@]}" -N -e 'select version()' 2>/dev/null)"
  CLIS=("${my_cli[*]}" "${ob_cli[*]}")
else
  echo "跳过 OceanBase（--mysql-only）"
  CLIS=("${my_cli[*]}")
fi

echo "=== 3/6 重建测试库 ($DB / $DB2) ==="
for cli_str in "${CLIS[@]}"; do
  read -r -a cli <<< "$cli_str"
  for db in "$DB" "$DB2"; do
    "${cli[@]}" -e "DROP DATABASE IF EXISTS \`$db\`; CREATE DATABASE \`$db\` CHARACTER SET utf8mb4;" >/dev/null 2>&1
  done
done

echo "=== 4/6 灌入一致 seed 数据（utf8mb4） ==="
for cli_str in "${CLIS[@]}"; do
  read -r -a cli <<< "$cli_str"
  for db in "$DB" "$DB2"; do
    "${cli[@]}" "$db" < "$SEED" >/dev/null 2>&1
  done
done

echo "=== 5/6 创建 MySQL 侧库对象（视图/过程/函数/触发器/事件） ==="
"${my_cli[@]}" < "$OBJECTS" >/dev/null 2>&1

echo "=== 6/6 校验基线一致 ==="
my_hex=$("${my_cli[@]}" -N -e "select hex(bio) from $DB.users where id=5" 2>/dev/null | tail -1)
if [ "$SKIP_OB" -eq 0 ]; then
  ob_hex=$("${ob_cli[@]}" -N -e "select hex(bio) from $DB.users where id=5" 2>/dev/null | grep -v -i warning | tail -1)
  if [ "$my_hex" != "$ob_hex" ]; then
    echo "ERROR: 两端中文编码不一致 (MySQL=$my_hex OB=$ob_hex)" >&2; exit 1
  fi
  echo "两端中文 bio hex 一致: $my_hex"
fi
echo "MySQL: $("${my_cli[@]}" -N -e "select 'users',count(*) from $DB.users union all select 'orders',count(*) from $DB.orders" 2>/dev/null | tr '\n' ' ')"
if [ "$SKIP_OB" -eq 0 ]; then
  echo "OB:    $("${ob_cli[@]}" -N -e "select 'users',count(*) from $DB.users union all select 'orders',count(*) from $DB.orders" 2>/dev/null | grep -v -i warning | tr '\n' ' ')"
fi
echo ""
echo "环境准备完成。"
