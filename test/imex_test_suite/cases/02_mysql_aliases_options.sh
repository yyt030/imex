#!/usr/bin/env bash
# 由 imex_test_suite 自动生成：别名全覆盖 + 关键选项组合测试（基于 MySQL 8.0）
# 依赖 01_mysql_all_commands.sh 先运行生成快照与导出文件
set -u
SUITE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck disable=SC1091
source "$SUITE_DIR/config.sh"
my_cli=(mysql -h"$MY_HOST" -P"$MY_PORT" -u"$MY_USER" -p"$MY_PASS" --default-character-set=utf8mb4)
RESULT="$WORK/results_mysql_aliases.tsv"
TOTAL=0; PANIC=0
log(){ local sec="$1" name="$2" expect="$3" code="$4" of="$5"; TOTAL=$((TOTAL+1));
  local ph=""; if [ -f "$of" ] && grep -qiE 'panic:|SIGSEGV|goroutine [0-9]+ \[running\]|runtime error:' "$of"; then ph="PANIC"; PANIC=$((PANIC+1)); fi
  printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$sec" "$name" "$expect" "$code" "$ph" "$of" >> "$RESULT"; }
run(){ local sec="$1" name="$2" expect="$3"; shift 3; local of="$OUTDIR/alias_$(printf '%s' "$name" | tr ' /' '__').out"
  "$@" >"$of" 2>&1; local c=$?; log "$sec" "$name" "$expect" "$c" "$of"; printf '[%-12s] %-42s exit=%s (expect %s)\n' "$sec" "$name" "$c" "$expect"; }
rm -f "$RESULT"; printf 'section\tcase\texpect\texit\tpanic\toutfile\n' > "$RESULT"

echo "################ 顶层别名 ################"
run alias "exp 别名" "exit0" $IME exp -D "$DB" -q "SELECT id FROM users" -o "$OUTDIR/a1.del" "${CONN[@]}" --log-level error
"${my_cli[@]}" -e "TRUNCATE TABLE $DB.users_imp;" 2>/dev/null
run alias "imp 别名" "exit0" $IME imp -D "$DB" -t users_imp -i "$OUTDIR/users.del" "${CONN[@]}" --log-level error
run alias "cmp 别名" "exit0" $IME cmp data -D "$DB" -t users "${CONN[@]}" --to-database "$DB2" --to-table users --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error

echo "################ list 别名（9） ################"
for pair in "col:columns" "dbs:databases" "evt:events" "func:functions" "idx:indexes" "proc:procedures" "sche:schemas" "tab:tables" "trg:triggers"; do
  a=${pair%%:*}; full=${pair##*:}
  case $a in
    col|idx) run alias "list $a 别名" "exit0" $IME list $a -D "$DB" -t users "${CONN[@]}" --log-level error ;;
    *) run alias "list $a 别名" "exit0" $IME list $a -D "$DB" "${CONN[@]}" --log-level error ;;
  esac
done

echo "################ show 别名（6） ################"
for pair in "evt:event" "func:function" "proc:procedure" "sche:schema" "tab:table" "trg:trigger"; do
  a=${pair%%:*}; full=${pair##*:}
  case $a in
    sche) run alias "show $a 别名" "exit0" $IME show $a "$DB" "${CONN[@]}" --log-level error ;;
    tab)  run alias "show $a 别名" "exit0" $IME show $a users -D "$DB" "${CONN[@]}" --log-level error ;;
    evt)  run alias "show $a 别名" "exit0" $IME show $a evt_touch -D "$DB" "${CONN[@]}" --log-level error ;;
    func) run alias "show $a 别名" "exit0" $IME show $a fn_user_age -D "$DB" "${CONN[@]}" --log-level error ;;
    proc) run alias "show $a 别名" "exit0" $IME show $a proc_count_users -D "$DB" "${CONN[@]}" --log-level error ;;
    trg)  run alias "show $a 别名" "exit0" $IME show $a trg_users_ai -D "$DB" "${CONN[@]}" --log-level error ;;
  esac
done

echo "################ catalog / compare 别名 ################"
run alias "catalog snap 别名" "exit0" $IME catalog snap -D "$DB" "${CONN[@]}" -o "$OUTDIR/a_snap.jsonl" --log-level error
run alias "compare cat 别名" "exit0" $IME compare cat "$OUTDIR/catalog.jsonl" "$OUTDIR/catalog2.jsonl"
run alias "compare prof 别名" "exit0" $IME compare prof "$OUTDIR/profile.jsonl" "$OUTDIR/profile2.jsonl"
for pair in "evt:event" "func:function" "proc:procedure" "sche:schema" "tab:table" "trg:trigger" "vars:variables"; do
  a=${pair%%:*}; full=${pair##*:}
  case $a in
    evt)  run alias "compare $a 别名" "exit0" $IME compare $a -D "$DB" -t evt_touch "${CONN[@]}" --to-database "$DB" --to-table evt_touch --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error ;;
    func) run alias "compare $a 别名" "exit0" $IME compare $a -D "$DB" -t fn_user_age "${CONN[@]}" --to-database "$DB" --to-table fn_user_age --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error ;;
    proc) run alias "compare $a 别名" "exit0" $IME compare $a -D "$DB" -t proc_count_users "${CONN[@]}" --to-database "$DB" --to-table proc_count_users --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error ;;
    sche) run alias "compare $a 别名" "exit0" $IME compare $a -D "$DB" -t "$DB" "${CONN[@]}" --to-database "$DB" --to-table "$DB" --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error ;;
    tab)  run alias "compare $a 别名" "exit0" $IME compare $a -D "$DB" -t users "${CONN[@]}" --to-database "$DB2" --to-table users --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error ;;
    trg)  run alias "compare $a 别名" "exit0" $IME compare $a -D "$DB" -t trg_users_ai "${CONN[@]}" --to-database "$DB" --to-table trg_users_ai --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error ;;
    vars) run alias "compare $a 别名" "exit0" $IME compare $a "${CONN[@]}" --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --log-level error ;;
  esac
done

echo "################ sqlfuzz 别名 ################"
run alias "sqlfuzz samp 别名" "exit0" $IME sqlfuzz samp "${CONN[@]}" -D "$DB" --sample-table users -o "$OUTDIR/a_snap2.json" --log-level error
run alias "sqlfuzz gen 别名" "exit0" $IME sqlfuzz gen --xml "$XML" --out-dir "$OUTDIR/a_fuzzsql" --sample-file "$OUTDIR/a_snap2.json" --seed 7 --log-level error
run alias "sqlfuzz run 正常" "exit0" $IME sqlfuzz run --sql-dir "$OUTDIR/a_fuzzsql" --report "$OUTDIR/a_left.jsonl" "${CONN[@]}" -D "$DB" --repeat 1 --warmup 0 --log-level error
run alias "sqlfuzz cmp 别名" "exit0" $IME sqlfuzz cmp --left-report "$OUTDIR/a_left.jsonl" --right-report "$OUTDIR/fz_right.jsonl"
run alias "sqlfuzz rpt 别名" "exit0" $IME sqlfuzz rpt -i "$OUTDIR/rptroot" -o "$OUTDIR/a_rpt.xlsx"
run alias "sqlfuzz bl 别名" "exit0" $IME sqlfuzz bl "${CONN[@]}" -D "$DB" -t users --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-database "$DB2" --to-user root --to-password secret --to-table users --fail-on-diff --log-level error

echo "################ 关键选项组合 ################"
run opts "export --compress zstd" "exit0" $IME export -D "$DB" -q "SELECT * FROM users" -o "$OUTDIR/c.zst" --compress zstd "${CONN[@]}" --log-level error
run opts "export --threads 2" "exit0" $IME export -D "$DB" -q "SELECT * FROM users" -o "$OUTDIR/c_threads.del" --threads 2 "${CONN[@]}" --log-level error
run opts "export -f sql --extended-insert" "exit0" $IME export -D "$DB" -q "SELECT * FROM users" -o "$OUTDIR/c_ext.sql" -f sql --extended-insert "${CONN[@]}" --log-level error
run opts "export --no-overwrite 重复" "exit1" $IME export -D "$DB" -q "SELECT * FROM users" -o "$OUTDIR/c.zst" --no-overwrite "${CONN[@]}" --log-level error
run opts "import -M insert_update" "exit0" $IME import -D "$DB" -t users_imp -i "$OUTDIR/users.del" -M insert_update "${CONN[@]}" --log-level error
run opts "import -M replace" "exit0" $IME import -D "$DB" -t users_imp -i "$OUTDIR/users.del" -M replace "${CONN[@]}" --log-level error
"${my_cli[@]}" -e "TRUNCATE TABLE $DB.users_imp;" 2>/dev/null
run opts "import --row-count 2" "exit0" $IME import -D "$DB" -t users_imp -i "$OUTDIR/users.del" --row-count 2 "${CONN[@]}" --log-level error
"${my_cli[@]}" -e "TRUNCATE TABLE $DB.users_imp;" 2>/dev/null
run opts "import --format sql" "exit0" $IME import -D "$DB" -t users_imp -i "$OUTDIR/users.sql" -f sql "${CONN[@]}" --log-level error
run opts "exec --output 文件" "exit0" $IME exec -D "$DB" "SELECT 1 AS a" -o "$OUTDIR/exec_out.txt" "${CONN[@]}" --log-level error
run opts "profile --sample-rows 3" "exit0" $IME profile -D "$DB" -t users --sample-rows 3 -o "$OUTDIR/p3.jsonl" "${CONN[@]}" --log-level error
run opts "compare data --fail-on-diff 相同" "exit0" $IME compare data -D "$DB" -t users "${CONN[@]}" --to-database "$DB2" --to-table users --to-engine mysql --to-host 127.0.0.1 --to-port 3306 --to-user root --to-password secret --fail-on-diff --log-level error
run opts "sqlfuzz rpt --fail-on-diff 相同" "exit0" $IME sqlfuzz rpt -i "$OUTDIR/rptroot" -o "$OUTDIR/a_rpt2.xlsx" --fail-on-diff

echo "################ 汇总 ################"
echo "TOTAL=$TOTAL PANIC=$PANIC"
awk -F'\t' 'NR>1 {e=$3; x=$4; if(!((e=="exit0"&&x=="0")||(e=="exit1"&&x=="1")||(e=="exit2"&&x=="2"))) print "MISMATCH:",$2,"expect="$e,"exit="$x}' "$RESULT"
