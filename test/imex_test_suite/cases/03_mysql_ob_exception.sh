#!/usr/bin/env bash
# 由 imex_test_suite 自动生成：sqlfuzz 跨引擎异常测试（MySQL 8.0 <-> OceanBase MySQL模式）
# 退出码约定: 0 成功 / 1 运行时错误 / 2 用法错误 / 3 差异门禁
set -u
SUITE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck disable=SC1091
source "$SUITE_DIR/config.sh"
ob_cli=(mysql -h"$OB_HOST" -P"$OB_PORT" -u"$OB_USER" -p"$OB_PASS" --default-character-set=utf8mb4)
RESULT="$WORK/results_ob_exception.tsv"

# 统计计数
TOTAL=0; PANIC=0; UNEXPECTED=0; FAIL=0

# 记录一行结果: run_case <章节> <用例名> <期望退出码描述> <实际退出码> <输出文件>
log_case() {
  local section="$1" name="$2" expect="$3" code="$4" outfile="$5"
  TOTAL=$((TOTAL+1))
  local panic_hit=""
  if [ -f "$outfile" ] && grep -qiE 'panic:|SIGSEGV|goroutine [0-9]+ \[running\]|runtime error:' "$outfile"; then
    panic_hit="PANIC"; PANIC=$((PANIC+1))
  fi
  printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$section" "$name" "$expect" "$code" "$panic_hit" "$outfile" >> "$RESULT"
}

# 执行命令并把 stdout+stderr 写入文件，捕获真实退出码
# run <outfile> <expect_desc> <section> <name> <cmd...>
run() {
  local outfile="$1" expect="$2" section="$3" name="$4"; shift 4
  "$@" >"$outfile" 2>&1
  local code=$?
  log_case "$section" "$name" "$expect" "$code" "$outfile"
  echo "[$section] $name => exit=$code expect=$expect"
}

rm -f "$RESULT"; printf 'section\tcase\texpect\texit\tpanic\toutfile\n' > "$RESULT"

echo "========== A. 跨引擎功能一致性（MySQL <-> OB） =========="

# A1. compare data 两库一致（users）
run "$WORK/A1_compare_data_users.out" "exit0" "A-consistency" \
  "compare data users MySQL vs OB 一致" \
  $IME compare data $MYSQL_COMMON -D ob_exc_src -t users \
    --to-engine mysql --to-host 127.0.0.1 --to-port 2881 --to-database ob_exc_src \
    --to-user root@test --to-password secret --to-table users --fail-on-diff --log-level error

# A2. compare data 两库一致（orders）
run "$WORK/A2_compare_data_orders.out" "exit0" "A-consistency" \
  "compare data orders MySQL vs OB 一致" \
  $IME compare data $MYSQL_COMMON -D ob_exc_src -t orders \
    --to-engine mysql --to-host 127.0.0.1 --to-port 2881 --to-database ob_exc_src \
    --to-user root@test --to-password secret --to-table orders --fail-on-diff --log-level error

# A3. compare data 数据篡改 -> exit3
"${ob_cli[@]}" -e "UPDATE ob_exc_dst.users SET balance=88888.88 WHERE id=2;" 2>/dev/null
run "$WORK/A3_compare_data_tamper.out" "exit3" "A-consistency" \
  "compare data OB侧篡改balance -> DIFFER门禁" \
  $IME compare data $MYSQL_COMMON -D ob_exc_src -t users \
    --to-engine mysql --to-host 127.0.0.1 --to-port 2881 --to-database ob_exc_dst \
    --to-user root@test --to-password secret --to-table users --fail-on-diff --log-level error
# 恢复
"${ob_cli[@]}" -e "UPDATE ob_exc_dst.users SET balance=3200.00 WHERE id=2;" 2>/dev/null

# A4. sample from MySQL
run "$WORK/A4_sample_mysql.out" "exit0" "A-consistency" \
  "sample MySQL users/orders" \
  $IME sqlfuzz sample $MYSQL_COMMON -D ob_exc_src --sample-table users,orders \
    -o "$WORK/snapshot_mysql.json" --log-level error

# A5. sample from OB
run "$WORK/A5_sample_ob.out" "exit0" "A-consistency" \
  "sample OB users/orders" \
  $IME sqlfuzz sample $OB_COMMON -D ob_exc_src --sample-table users,orders \
    -o "$WORK/snapshot_ob.json" --log-level error

# A6. gen 离线（用 MySQL 快照）
run "$WORK/A6_gen.out" "exit0" "A-consistency" \
  "gen 离线生成SQL(seed=42)" \
  $IME sqlfuzz gen --xml "$XML" --out-dir "$WORK/sql" --sample-file "$WORK/snapshot_mysql.json" \
    --seed 42 --log-level error

# A7. run on MySQL
run "$WORK/A7_run_mysql.out" "exit0" "A-consistency" \
  "run MySQL 源端" \
  $IME sqlfuzz run --sql-dir "$WORK/sql" --report "$WORK/left.jsonl" \
    $MYSQL_COMMON -D ob_exc_src --repeat 2 --warmup 1 --log-level error

# A8. run on OB
run "$WORK/A8_run_ob.out" "exit0" "A-consistency" \
  "run OB 目标端" \
  $IME sqlfuzz run --sql-dir "$WORK/sql" --report "$WORK/right.jsonl" \
    $OB_COMMON -D ob_exc_src --repeat 2 --warmup 1 --log-level error

# A9. cmp 一致 -> exit0
run "$WORK/A9_cmp_same.out" "exit0" "A-consistency" \
  "cmp MySQL vs OB 一致样本" \
  $IME sqlfuzz cmp --left-report "$WORK/left.jsonl" --right-report "$WORK/right.jsonl" \
    --fail-on-diff

# A10. 注入 run 报告差异 -> cmp exit3
cp "$WORK/right.jsonl" "$WORK/right_tampered.jsonl"
python3 - "$WORK/right_tampered.jsonl" <<'PY'
import sys, json
p=sys.argv[1]
lines=open(p).read().splitlines()
out=[]
for i,l in enumerate(lines):
    try:
        o=json.loads(l)
        if i==0:
            # 篡改第一行的 results 第一个单元格
            if isinstance(o.get('result'),dict):
                o['result']['rows']=[['TAMPERED']]
            elif 'rows' in o:
                o['rows']=[['TAMPERED']]
        out.append(json.dumps(o,ensure_ascii=False))
    except Exception:
        out.append(l)
open(p,'w').write('\n'.join(out)+'\n')
PY
run "$WORK/A10_cmp_diff.out" "exit3-DIFFER" "A-consistency" \
  "cmp 注入结果差异 -> DIFFER门禁" \
  $IME sqlfuzz cmp --left-report "$WORK/left.jsonl" --right-report "$WORK/right_tampered.jsonl" \
    --fail-on-diff

echo "========== B. 异常输入健壮性（MySQL 端） =========="

# B-MySQL: 缺必填参数
run "$WORK/B_mysql_sample_missing.out" "exit2" "B-mysql-abuse" \
  "sample 缺 -E/-D -> exit2" $IME sqlfuzz sample --log-level error
run "$WORK/B_mysql_gen_missing.out" "exit2" "B-mysql-abuse" \
  "gen 缺 --xml/--out-dir -> exit2" $IME sqlfuzz gen --log-level error
run "$WORK/B_mysql_run_missing.out" "exit2" "B-mysql-abuse" \
  "run 缺 --sql-dir/--report -> exit2" $IME sqlfuzz run --log-level error

# B-MySQL: 错误连接
run "$WORK/B_mysql_bad_port.out" "exit1" "B-mysql-abuse" \
  "sample 错误端口 -> exit1" $IME sqlfuzz sample $MYSQL_COMMON -D ob_exc_src \
    --sample-table users -P 39999 -o "$WORK/bad.json" --log-level error
run "$WORK/B_mysql_bad_pwd.out" "exit1" "B-mysql-abuse" \
  "sample 错误密码 -> exit1" $IME sqlfuzz sample -E mysql -h 127.0.0.1 -P 3306 \
    -u root -p wrongpwd -D ob_exc_src --sample-table users -o "$WORK/bad2.json" --log-level error

# B-MySQL: 坏值
run "$WORK/B_mysql_bad_engine.out" "exit2" "B-mysql-abuse" \
  "sample --engine bogus -> exit2" $IME sqlfuzz sample -E bogus -D ob_exc_src \
    --sample-table users -o "$WORK/bad3.json" --log-level error
run "$WORK/B_mysql_sample_rows0.out" "exit2" "B-mysql-abuse" \
  "sample --sample-rows 0 -> exit2" $IME sqlfuzz sample $MYSQL_COMMON -D ob_exc_src \
    --sample-table users --sample-rows 0 -o "$WORK/bad4.json" --log-level error

# B-MySQL: 不存在的表
run "$WORK/B_mysql_no_table.out" "exit1" "B-mysql-abuse" \
  "sample 不存在表 -> exit1" $IME sqlfuzz sample $MYSQL_COMMON -D ob_exc_src \
    --sample-table no_such_table -o "$WORK/bad5.json" --log-level error

echo "========== C. 异常输入健壮性（OB 端） =========="

run "$WORK/C_ob_sample_missing.out" "exit2" "C-ob-abuse" \
  "OB sample 缺 -E -> exit2" $IME sqlfuzz sample -D ob_exc_src --log-level error
run "$WORK/C_ob_bad_port.out" "exit1" "C-ob-abuse" \
  "OB sample 错误端口 -> exit1" $IME sqlfuzz sample $OB_COMMON -D ob_exc_src \
    --sample-table users -P 39999 -o "$WORK/ob_bad.json" --log-level error
run "$WORK/C_ob_bad_pwd.out" "exit1" "C-ob-abuse" \
  "OB sample 错误密码 -> exit1" $IME sqlfuzz sample -E mysql -h 127.0.0.1 -P 2881 \
    -u root@test -p wrongpwd -D ob_exc_src --sample-table users -o "$WORK/ob_bad2.json" --log-level error
run "$WORK/C_ob_no_table.out" "exit1" "C-ob-abuse" \
  "OB sample 不存在表 -> exit1" $IME sqlfuzz sample $OB_COMMON -D ob_exc_src \
    --sample-table no_such_table -o "$WORK/ob_bad3.json" --log-level error
run "$WORK/C_ob_bad_charset.out" "exit2" "C-ob-abuse" \
  "OB sample --default-charset bogus -> exit2" $IME sqlfuzz sample $OB_COMMON -D ob_exc_src \
    --sample-table users --default-charset bogus -o "$WORK/ob_bad4.json" --log-level error

echo "========== D. 离线异常（畸形文件，不连库） =========="

# 坏 XML
printf 'not xml <<<' > "$WORK/bad.xml"
run "$WORK/D_badxml.out" "exit1" "D-offline-abuse" \
  "gen 坏XML -> exit1" $IME sqlfuzz gen --xml "$WORK/bad.xml" --out-dir "$WORK/badout" \
    --sample-file "$WORK/snapshot_mysql.json" --log-level error

# 坏 JSONL (cmp)
printf '{bad json\n' > "$WORK/bad_left.jsonl"
cp "$WORK/right.jsonl" "$WORK/bad_right.jsonl"
run "$WORK/D_badjson.out" "exit1" "D-offline-abuse" \
  "cmp 坏JSONL -> exit1" $IME sqlfuzz cmp --left-report "$WORK/bad_left.jsonl" \
    --right-report "$WORK/bad_right.jsonl"

# 缺失报告文件
run "$WORK/D_nojson.out" "exit1" "D-offline-abuse" \
  "cmp 报告文件不存在 -> exit1" $IME sqlfuzz cmp --left-report "$WORK/nope.jsonl" \
    --right-report "$WORK/nope2.jsonl"

# rpt 空目录
mkdir -p "$WORK/empty_rpt"
run "$WORK/D_rpt_empty.out" "exit1" "D-offline-abuse" \
  "rpt 空目录 -> exit1" $IME sqlfuzz rpt -i "$WORK/empty_rpt"

# rpt 输出同路径（v0.95.0 修复点）
mkdir -p "$WORK/rpt_case"
cp "$WORK/left.jsonl" "$WORK/rpt_case/left.jsonl"
cp "$WORK/right.jsonl" "$WORK/rpt_case/right.jsonl"
mkdir -p "$WORK/rpt_case/sql"
cp "$WORK"/sql/*.sql "$WORK/rpt_case/sql/" 2>/dev/null
run "$WORK/D_rpt_samepath.out" "exit2" "D-offline-abuse" \
  "rpt --output与--markdown同路径 -> exit2" $IME sqlfuzz rpt -i "$WORK/rpt_case" \
    -o "$WORK/same.xlsx" --markdown "$WORK/same.xlsx"

echo "========== 汇总 =========="
echo "TOTAL=$TOTAL PANIC=$PANIC"
echo "结果明细见: $RESULT"
echo "--- 非预期退出码/异常检查 ---"
awk -F'\t' 'NR>1 {print $1"|"$2"|expect="$3"|exit="$4"|"$5}' "$RESULT"
