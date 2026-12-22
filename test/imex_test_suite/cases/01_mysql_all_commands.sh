#!/usr/bin/env bash
# 由 imex_test_suite 自动生成：全命令全子命令全量测试（基于 MySQL 8.0）
# 请在套件根目录先执行 bash setup.sh，再运行本脚本
set -u
SUITE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck disable=SC1091
source "$SUITE_DIR/config.sh"
my_cli=(mysql -h"$MY_HOST" -P"$MY_PORT" -u"$MY_USER" -p"$MY_PASS" --default-character-set=utf8mb4)
RESULT="$WORK/results_mysql_all_commands.tsv"

TOTAL=0; PANIC=0; UNEXPECTED=0
log(){ local sec="$1" name="$2" expect="$3" code="$4" of="$5"; TOTAL=$((TOTAL+1));
  local ph=""; if [ -f "$of" ] && grep -qiE 'panic:|SIGSEGV|goroutine [0-9]+ \[running\]|runtime error:' "$of"; then ph="PANIC"; PANIC=$((PANIC+1)); fi
  printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$sec" "$name" "$expect" "$code" "$ph" "$of" >> "$RESULT"; }
run(){ local sec="$1" name="$2" expect="$3"; shift 3; local of="$OUTDIR/$(printf '%s' "$name" | tr ' /' '__').out"
  "$@" >"$of" 2>&1; local c=$?; log "$sec" "$name" "$expect" "$c" "$of"; printf '[%-14s] %-40s exit=%s (expect %s)\n' "$sec" "$name" "$c" "$expect"; }

rm -f "$RESULT"; printf 'section\tcase\texpect\texit\tpanic\toutfile\n' > "$RESULT"

echo "################ 顶层命令 ################"
# version
run version "version 正常" "exit0" $IME version
run version "version 异常-多余flag" "exit2" $IME version --bogus
# help
run help "help 正常" "exit0" $IME help
run help "help export" "exit0" $IME help export
# encrypt
run encrypt "encrypt 正常-加密密码" "exit0" env IMEX_KEY=testkey123 $IME encrypt mypassword
run encrypt "encrypt 异常-无IMEX_KEY" "exit1" env -u IMEX_KEY $IME encrypt mypassword
run encrypt "encrypt 异常-未知flag" "exit2" $IME encrypt --bogus
# catalog (父命令)
run catalog "catalog 父命令无子命令" "exit2" $IME catalog
# catalog snapshot
run catalog "catalog snapshot 正常" "exit0" $IME catalog snapshot -D "$DB" "${CONN[@]}" -o "$OUTDIR/catalog.jsonl" --log-level error
run catalog "catalog snapshot 无-D" "exit0" $IME catalog snapshot "${CONN[@]}" -o "$OUTDIR/catalog2.jsonl"

echo "################ export ################"
run export "export del 正常" "exit0" $IME export -D "$DB" -q "SELECT * FROM users" -o "$OUTDIR/users.del" "${CONN[@]}" --log-level error
run export "export sql 正常" "exit0" $IME export -D "$DB" -q "SELECT * FROM users" -o "$OUTDIR/users.sql" -f sql "${CONN[@]}" --log-level error
run export "export parquet 正常" "exit0" $IME export -D "$DB" -q "SELECT * FROM users" -o "$OUTDIR/users.parquet" -f parquet "${CONN[@]}" --log-level error
run export "export --query 正常" "exit0" $IME export -D "$DB" -o "$OUTDIR/q.del" -q "SELECT id,user_name FROM users" "${CONN[@]}" --log-level error
run export "export 缺-o" "exit2" $IME export -D "$DB" -q "SELECT * FROM users" "${CONN[@]}" --log-level error
run export "export 缺-E" "exit2" $IME export -D "$DB" -q "SELECT * FROM users" -o "$OUTDIR/x.del" -h 127.0.0.1 --log-level error
run export "export 坏format" "exit2" $IME export -D "$DB" -q "SELECT * FROM users" -o "$OUTDIR/x.del" -f bogus "${CONN[@]}" --log-level error

echo "################ import ################"
# 先造一张空表
"${my_cli[@]}" "$DB" 2>/dev/null <<'SQL'
DROP TABLE IF EXISTS users_imp;
CREATE TABLE users_imp LIKE users;
SQL
run import "import del 正常" "exit0" $IME import -D "$DB" -t users_imp -i "$OUTDIR/users.del" "${CONN[@]}" --log-level error
run import "import 缺-i" "exit2" $IME import -D "$DB" -t users_imp "${CONN[@]}" --log-level error
run import "import 缺-E" "exit2" $IME import -D "$DB" -t users_imp -i "$OUTDIR/users.del" -h 127.0.0.1 --log-level error
run import "import 不存在文件" "exit1" $IME import -D "$DB" -t users_imp -i "$OUTDIR/nope.del" "${CONN[@]}" --log-level error

echo "################ exec ################"
run exec "exec SELECT 正常" "exit0" $IME exec -D "$DB" "SELECT COUNT(*) FROM users" "${CONN[@]}" --log-level error
echo 'SELECT 1 AS a;' > "$OUTDIR/exec.sql"
run exec "exec -f 文件正常" "exit0" $IME exec -D "$DB" -f "$OUTDIR/exec.sql" "${CONN[@]}" --log-level error
run exec "exec 缺-E" "exit2" $IME exec -D "$DB" "SELECT 1" -h 127.0.0.1 --log-level error
run exec "exec 错误SQL" "exit1" $IME exec -D "$DB" "SELECT * FROM no_such_table_xyz" "${CONN[@]}" --log-level error

echo "################ profile ################"
run profile "profile 正常" "exit0" $IME profile -D "$DB" -t users -o "$OUTDIR/profile.jsonl" "${CONN[@]}" --log-level error
run profile "profile 缺-t" "exit2" $IME profile -D "$DB" -o "$OUTDIR/p.jsonl" "${CONN[@]}" --log-level error
run profile "profile 缺-E" "exit2" $IME profile -D "$DB" -t users -h 127.0.0.1 --log-level error

echo "################ list 子命令（10） ################"
for obj in databases schemas tables views columns indexes triggers procedures events functions; do
  case $obj in
    columns|indexes) run "list" "list $obj 正常" "exit0" $IME list $obj -D "$DB" -t users "${CONN[@]}" --log-level error ;;
    *) run "list" "list $obj 正常" "exit0" $IME list $obj -D "$DB" "${CONN[@]}" --log-level error ;;
  esac
done
run list "list tables 缺-E" "exit2" $IME list tables -D "$DB" -h 127.0.0.1 --log-level error
run list "list columns 缺-t" "exit2" $IME list columns -D "$DB" "${CONN[@]}" --log-level error
run list "list 未知对象" "exit2" $IME list bogusobj -D "$DB" "${CONN[@]}" --log-level error

echo "################ show 子命令（7） ################"
run show "show schema 正常" "exit0" $IME show schema "$DB" "${CONN[@]}" --log-level error
run show "show table 正常" "exit0" $IME show table users -D "$DB" "${CONN[@]}" --log-level error
run show "show view 正常" "exit0" $IME show view v_active_users -D "$DB" "${CONN[@]}" --log-level error
run show "show procedure 正常" "exit0" $IME show procedure proc_count_users -D "$DB" "${CONN[@]}" --log-level error
run show "show function 正常" "exit0" $IME show function fn_user_age -D "$DB" "${CONN[@]}" --log-level error
run show "show trigger 正常" "exit0" $IME show trigger trg_users_ai -D "$DB" "${CONN[@]}" --log-level error
run show "show event 正常" "exit0" $IME show event evt_touch -D "$DB" "${CONN[@]}" --log-level error
run show "show table 不存在对象" "exit1" $IME show table no_such_tbl -D "$DB" "${CONN[@]}" --log-level error
run show "show table 缺-E" "exit2" $IME show table users -D "$DB" -h 127.0.0.1 --log-level error

echo "################ compare 子命令（11） ################"
# 准备相同的两份快照/profile，用于离线 compare
cp "$OUTDIR/catalog.jsonl" "$OUTDIR/catalog2.jsonl"
cp "$OUTDIR/profile.jsonl" "$OUTDIR/profile2.jsonl"
# 双连接参数（同实例不同库，结构/数据一致）
TO=(-E mysql -h 127.0.0.1 -P 3306 -u root -p secret)
# compare data
run compare "compare data 相同" "exit0" $IME compare data -D "$DB" -t users "${CONN[@]}" --to-database "$DB2" --to-table users --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error
# compare table
run compare "compare table 相同" "exit0" $IME compare table -D "$DB" -t users "${CONN[@]}" --to-database "$DB2" --to-table users --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error
# compare schema
run compare "compare schema 相同" "exit0" $IME compare schema -D "$DB" -t "$DB" "${CONN[@]}" --to-database "$DB2" --to-table "$DB2" --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error
# compare view
run compare "compare view 相同" "exit0" $IME compare view -D "$DB" -t v_active_users "${CONN[@]}" --to-database "$DB" --to-table v_active_users --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error
# compare trigger
run compare "compare trigger 相同" "exit0" $IME compare trigger -D "$DB" -t trg_users_ai "${CONN[@]}" --to-database "$DB" --to-table trg_users_ai --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error
# compare procedure
run compare "compare procedure 相同" "exit0" $IME compare procedure -D "$DB" -t proc_count_users "${CONN[@]}" --to-database "$DB" --to-table proc_count_users --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error
# compare function
run compare "compare function 相同" "exit0" $IME compare function -D "$DB" -t fn_user_age "${CONN[@]}" --to-database "$DB" --to-table fn_user_age --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error
# compare event
run compare "compare event 相同" "exit0" $IME compare event -D "$DB" -t evt_touch "${CONN[@]}" --to-database "$DB" --to-table evt_touch --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error
# compare catalog (offline)
run compare "compare catalog 相同" "exit0" $IME compare catalog "$OUTDIR/catalog.jsonl" "$OUTDIR/catalog2.jsonl"
# compare profile (offline)
run compare "compare profile 相同" "exit0" $IME compare profile "$OUTDIR/profile.jsonl" "$OUTDIR/profile2.jsonl"
# compare variables (live, 同实例应该全同)
run compare "compare variables 同实例" "exit0" $IME compare variables "${CONN[@]}" --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error
# 异常路径
run compare "compare data 缺--to-database" "exit2" $IME compare data -D "$DB" -t users "${CONN[@]}" --to-table users --to-engine mysql --log-level error
run compare "compare catalog 缺文件" "exit1" $IME compare catalog "$OUTDIR/nope1.jsonl" "$OUTDIR/nope2.jsonl"

echo "################ sqlfuzz 子命令（6） ################"
# sample
run sqlfuzz "sqlfuzz sample 正常" "exit0" $IME sqlfuzz sample "${CONN[@]}" -D "$DB" --sample-table users -o "$OUTDIR/snap.json" --log-level error
# gen
run sqlfuzz "sqlfuzz gen 正常" "exit0" $IME sqlfuzz gen --xml "$XML" --out-dir "$OUTDIR/fuzzsql" --sample-file "$OUTDIR/snap.json" --seed 42 --log-level error
# run
run sqlfuzz "sqlfuzz run 正常" "exit0" $IME sqlfuzz run --sql-dir "$OUTDIR/fuzzsql" --report "$OUTDIR/fz_left.jsonl" "${CONN[@]}" -D "$DB" --repeat 1 --warmup 0 --log-level error
run sqlfuzz "sqlfuzz run 目标端正常" "exit0" $IME sqlfuzz run --sql-dir "$OUTDIR/fuzzsql" --report "$OUTDIR/fz_right.jsonl" "${CONN[@]}" -D "$DB2" --repeat 1 --warmup 0 --log-level error
# cmp
run sqlfuzz "sqlfuzz cmp 相同" "exit0" $IME sqlfuzz cmp --left-report "$OUTDIR/fz_left.jsonl" --right-report "$OUTDIR/fz_right.jsonl" --fail-on-diff
# rpt
mkdir -p "$OUTDIR/rptroot/rptcase/sql"
cp "$OUTDIR/fz_left.jsonl" "$OUTDIR/rptroot/rptcase/left.jsonl"
cp "$OUTDIR/fz_right.jsonl" "$OUTDIR/rptroot/rptcase/right.jsonl"
cp "$OUTDIR"/fuzzsql/*.sql "$OUTDIR/rptroot/rptcase/sql/" 2>/dev/null
run sqlfuzz "sqlfuzz rpt 正常" "exit0" $IME sqlfuzz rpt -i "$OUTDIR/rptroot" -o "$OUTDIR/rpt.xlsx" --markdown "$OUTDIR/rpt.md"
# baseline
run sqlfuzz "sqlfuzz baseline 相同" "exit0" $IME sqlfuzz baseline "${CONN[@]}" -D "$DB" -t users --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-database "$DB2" --to-user root --to-password secret --to-table users --fail-on-diff --log-level error
# 异常
run sqlfuzz "sqlfuzz gen 缺--xml" "exit2" $IME sqlfuzz gen --out-dir "$OUTDIR/x" --log-level error
run sqlfuzz "sqlfuzz run 缺--sql-dir" "exit2" $IME sqlfuzz run --report "$OUTDIR/x.jsonl" --log-level error
run sqlfuzz "sqlfuzz cmp 坏报告" "exit1" $IME sqlfuzz cmp --left-report "$OUTDIR/nope.jsonl" --right-report "$OUTDIR/nope2.jsonl"

echo "################ 帮助面 / 全局 flag ################"
run helpall "imex --help" "exit0" $IME --help
run helpall "imex -h" "exit0" $IME -h
run helpall "imex 无参数" "exit0" $IME
run helpall "imex 未知命令" "exit2" $IME nosuchcmd
run helpall "imex --version" "exit2" $IME --version
run helpall "imex --error-stack version" "exit0" $IME --error-stack version
run helpall "imex --no-sql-tag version" "exit0" $IME --no-sql-tag version
run helpall "imex --echo-sql-values version" "exit0" $IME --echo-sql-values version
run helpall "imex version --bogus-global" "exit2" $IME version --bogus-global

echo "################ 汇总 ################"
echo "TOTAL=$TOTAL PANIC=$PANIC"
echo "结果明细: $RESULT"
echo "--- 非 exit 预期符合性核对（expect 与 exit 不符的） ---"
awk -F'\t' 'NR>1 {e=$3; x=$4; ok=0; if(e=="exit0"&&x=="0")ok=1; if(e=="exit1"&&x=="1")ok=1; if(e=="exit2"&&x=="2")ok=1; if(!ok) print $1"|"$2"|expect="$e"|exit="$x"|"$5}' "$RESULT"
