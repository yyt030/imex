#!/usr/bin/env bash
# 由 imex_test_suite 自动生成：sqlfuzz 跨引擎深度异常对比测试
# 聚焦: DML事务语义两端一致性 / 真实数据差异归因 / 大小账号分层采样
# 依赖 03_mysql_ob_exception.sh 先运行生成 SQL 与报告
set -u
SUITE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck disable=SC1091
source "$SUITE_DIR/config.sh"
my_cli=(mysql -h"$MY_HOST" -P"$MY_PORT" -u"$MY_USER" -p"$MY_PASS" --default-character-set=utf8mb4)
ob_cli=(mysql -h"$OB_HOST" -P"$OB_PORT" -u"$OB_USER" -p"$OB_PASS" --default-character-set=utf8mb4)
RESULT="$WORK/results_ob_deep.tsv"
MYSQL="${my_cli[*]} -N"
OB="${ob_cli[*]} -N"

TOTAL=0; PANIC=0
log_case(){ local s="$1" n="$2" e="$3" c="$4" o="$5"; TOTAL=$((TOTAL+1));
  local ph=""; if [ -f "$o" ] && grep -qiE 'panic:|SIGSEGV|goroutine [0-9]+ \[running\]|runtime error:' "$o"; then ph="PANIC"; PANIC=$((PANIC+1)); fi
  printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$s" "$n" "$e" "$c" "$ph" "$o" >> "$RESULT"; }
run(){ local o="$1" e="$2" s="$3" n="$4"; shift 4; "$@" >"$o" 2>&1; local c=$?; log_case "$s" "$n" "$e" "$c" "$o"; echo "[$s] $n => exit=$c (expect $e)"; }

rm -f "$RESULT"; printf 'section\tcase\texpect\texit\tpanic\toutfile\n' > "$RESULT"

echo "========== E. DML 事务语义两端一致性 =========="
# 造一个只含 DML 的 SQL 目录（从生成的SQL中挑 insert/update/delete）
mkdir -p "$WORK/dml_sql"
rm -f "$WORK/dml_sql"/*.sql
for f in "$WORK"/sql/*.sql; do
  head -1 "$f" | grep -qiE 'UPDATE|INSERT|DELETE' && cp "$f" "$WORK/dml_sql/"
done
echo "DML SQL 文件数: $(ls "$WORK/dml_sql"/*.sql 2>/dev/null | wc -l)"

# 记录两端篡改前行数
MY_BEFORE=$($MYSQL -e "select count(*) from ob_exc_src.users;" 2>/dev/null | tail -1)
OB_BEFORE=$($OB -e "select count(*) from ob_exc_src.users;" 2>/dev/null | grep -v Warning | tail -1)
echo "篡改前 users 行数: MySQL=$MY_BEFORE OB=$OB_BEFORE"

# E1 默认回滚: 两端 run DML
run "$WORK/E1_dml_mysql.out" "exit0" "E-dml-txn" "DML默认回滚 run MySQL" \
  $IME sqlfuzz run --sql-dir "$WORK/dml_sql" --report "$WORK/dml_left.jsonl" \
    $MYSQL_COMMON -D ob_exc_src --repeat 1 --warmup 0 --log-level error
run "$WORK/E2_dml_ob.out" "exit0" "E-dml-txn" "DML默认回滚 run OB" \
  $IME sqlfuzz run --sql-dir "$WORK/dml_sql" --report "$WORK/dml_right.jsonl" \
    $OB_COMMON -D ob_exc_src --repeat 1 --warmup 0 --log-level error
MY_AFTER_ROLLBACK=$($MYSQL -e "select count(*) from ob_exc_src.users;" 2>/dev/null | tail -1)
OB_AFTER_ROLLBACK=$($OB -e "select count(*) from ob_exc_src.users;" 2>/dev/null | grep -v Warning | tail -1)
echo "回滚后 users 行数: MySQL=$MY_AFTER_ROLLBACK OB=$OB_AFTER_ROLLBACK"
if [ "$MY_BEFORE" = "$MY_AFTER_ROLLBACK" ] && [ "$OB_BEFORE" = "$OB_AFTER_ROLLBACK" ]; then
  printf 'E-dml-txn\t默认回滚两端零污染\texit0-rows-unchanged\t0\t\tPASS\n' >> "$RESULT"; TOTAL=$((TOTAL+1))
else
  printf 'E-dml-txn\t默认回滚两端零污染\texit0-rows-unchanged\t1\t\tFAIL(MySQL:%s->%s OB:%s->%s)\n' "$MY_BEFORE" "$MY_AFTER_ROLLBACK" "$OB_BEFORE" "$OB_AFTER_ROLLBACK" >> "$RESULT"; TOTAL=$((TOTAL+1))
fi

# E3 cmp DML 回滚报告一致
run "$WORK/E3_dml_cmp.out" "exit0" "E-dml-txn" "DML回滚两端报告一致" \
  $IME sqlfuzz cmp --left-report "$WORK/dml_left.jsonl" --right-report "$WORK/dml_right.jsonl" --fail-on-diff

echo "========== F. 真实数据篡改跨引擎差异归因 =========="
# 篡改 OB ob_exc_dst 一行 balance，MySQL 用 ob_exc_src，compare data 定位差异
$OB -e "UPDATE ob_exc_dst.users SET balance=999999.99 WHERE id=3;" 2>/dev/null
run "$WORK/F1_tamper_compare_data.out" "exit3" "F-attribution" "OB侧balance篡改 compare data DIFFER门禁" \
  $IME compare data $MYSQL_COMMON -D ob_exc_src -t users \
    --to-engine mysql --to-host 127.0.0.1 --to-port 2881 --to-database ob_exc_dst \
    --to-user root@test --to-password secret --to-table users --fail-on-diff --log-level error
# 恢复
$OB -e "UPDATE ob_exc_dst.users SET balance=98765.43 WHERE id=3;" 2>/dev/null

# F2 run 两端用不同库(源src vs 目标dst被篡改) -> cmp 定位到具体单元格
$OB -e "UPDATE ob_exc_dst.users SET user_name='HACKED' WHERE id=1;" 2>/dev/null
run "$WORK/F2_run_ob_tampered.out" "exit0" "F-attribution" "run OB篡改库(单侧报错非致命)" \
  $IME sqlfuzz run --sql-dir "$WORK/sql" --report "$WORK/tampered_right.jsonl" \
    $OB_COMMON -D ob_exc_dst --repeat 1 --warmup 0 --log-level error
run "$WORK/F3_cmp_attribution.out" "exit3" "F-attribution" "cmp 真实篡改差异归因门禁" \
  $IME sqlfuzz cmp --left-report "$WORK/left.jsonl" --right-report "$WORK/tampered_right.jsonl" --fail-on-diff
# 恢复
$OB -e "UPDATE ob_exc_dst.users SET user_name='alice' WHERE id=1;" 2>/dev/null

echo "========== G. 大小账号分层采样两端一致性 =========="
# 加一个小账号(余额极低)到大账号集群
$MYSQL -e "INSERT INTO ob_exc_src.users VALUES (100,'tiny','tiny@example.com',20,0.01,1,'2025-01-01 00:00:00','tiny account');" 2>/dev/null
$OB -e "INSERT INTO ob_exc_src.users VALUES (100,'tiny','tiny@example.com',20,0.01,1,'2025-01-01 00:00:00','tiny account');" 2>/dev/null
# 默认头部采样(sample-rows=3)是否漏掉小账号 id=100
run "$WORK/G1_sample_head_mysql.out" "exit0" "G-stratify" "MySQL默认头部采样(漏小账号)" \
  $IME sqlfuzz sample $MYSQL_COMMON -D ob_exc_src --sample-table users --sample-rows 3 -o "$WORK/g_head_mysql.json" --log-level error
run "$WORK/G2_sample_head_ob.out" "exit0" "G-stratify" "OB默认头部采样(漏小账号)" \
  $IME sqlfuzz sample $OB_COMMON -D ob_exc_src --sample-table users --sample-rows 3 -o "$WORK/g_head_ob.json" --log-level error
# 分层采样 --stratify-by id 让小账号进值池
run "$WORK/G3_sample_strat_mysql.out" "exit0" "G-stratify" "MySQL分层采样(含小账号)" \
  $IME sqlfuzz sample $MYSQL_COMMON -D ob_exc_src --sample-table users --stratify-by id --stratify-groups 20 -o "$WORK/g_strat_mysql.json" --log-level error
run "$WORK/G4_sample_strat_ob.out" "exit0" "G-stratify" "OB分层采样(含小账号)" \
  $IME sqlfuzz sample $OB_COMMON -D ob_exc_src --sample-table users --stratify-by id --stratify-groups 20 -o "$WORK/g_strat_ob.json" --log-level error
echo "--- 小账号 id=100 是否进入采样值池 ---"
echo -n "MySQL默认: "; grep -o '"100"' "$WORK/g_head_mysql.json" | head -1 || echo "未进入"
echo -n "OB默认: "; grep -o '"100"' "$WORK/g_head_ob.json" | head -1 || echo "未进入"
echo -n "MySQL分层: "; grep -o '"100"' "$WORK/g_strat_mysql.json" | head -1 || echo "未进入"
echo -n "OB分层: "; grep -o '"100"' "$WORK/g_strat_ob.json" | head -1 || echo "未进入"
# 清理小账号
$MYSQL -e "DELETE FROM ob_exc_src.users WHERE id=100;" 2>/dev/null
$OB -e "DELETE FROM ob_exc_src.users WHERE id=100;" 2>/dev/null

echo "========== 汇总 =========="
echo "TOTAL=$TOTAL PANIC=$PANIC"
echo "结果明细: $RESULT"
awk -F'\t' 'NR>1{print $1"|"$2"|expect="$3"|exit="$4"|"$5"|"$6}' "$RESULT"
