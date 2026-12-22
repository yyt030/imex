#!/usr/bin/env bash
# imex 测试套件统一配置（被各脚本 source，也可通过环境变量覆盖）
set -u

SUITE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WORK="${WORK:-$SUITE_DIR/results}"
OUTDIR="$WORK/out"
XML="${XML:-$SUITE_DIR/assets/UserMapper.xml}"

# 被测二进制（可通过 IME=/path/to/imex 覆盖；默认自动定位仓库 bin/imex）
DEFAULT_IME="$SUITE_DIR/../../bin/imex"
if [ ! -x "$DEFAULT_IME" ]; then DEFAULT_IME="/workspace/imex/bin/imex"; fi
IME="${IME:-$DEFAULT_IME}"

# MySQL 8.0 连接
MYSQL_CONTAINER="${MYSQL_CONTAINER:-imex-mysql8}"
MY_HOST="${MY_HOST:-127.0.0.1}"
MY_PORT="${MY_PORT:-3306}"
MY_USER="${MY_USER:-root}"
MY_PASS="${MY_PASS:-secret}"

# OceanBase（MySQL 模式，业务租户 test）
OB_HOST="${OB_HOST:-127.0.0.1}"
OB_PORT="${OB_PORT:-2881}"
OB_USER="${OB_USER:-root@test}"
OB_PASS="${OB_PASS:-secret}"

# 测试库名
DB="${DB:-ob_exc_src}"
DB2="${DB2:-ob_exc_dst}"

# imex 双端连接参数（数组版，bash 安全展开；用于全命令测试）
CONN=(-E mysql -h "$MY_HOST" -P "$MY_PORT" -u "$MY_USER" -p "$MY_PASS")
OB_CONN=(-E mysql -h "$OB_HOST" -P "$OB_PORT" -u "$OB_USER" -p "$OB_PASS")

# imex 双端连接参数（字符串版，用于跨引擎异常测试的历史脚本写法）
MYSQL_COMMON="-E mysql -h $MY_HOST -P $MY_PORT -u $MY_USER -p $MY_PASS"
OB_COMMON="-E mysql -h $OB_HOST -P $OB_PORT -u $OB_USER -p $OB_PASS"

# 直连数据库客户端（强制 utf8mb4，避免中文双重编码）
MYSQL_CLI="mysql -h$MY_HOST -P$MY_PORT -u$MY_USER -p$MY_PASS --default-character-set=utf8mb4"
OB_CLI="mysql -h$OB_HOST -P$OB_PORT -u$OB_USER -p$OB_PASS --default-character-set=utf8mb4"

mkdir -p "$WORK" "$OUTDIR"
