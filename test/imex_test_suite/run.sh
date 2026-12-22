#!/usr/bin/env bash
# imex 测试套件一键入口
# 用法:
#   bash run.sh             # 全部（环境准备 + 4 组测试 + 汇总）
#   bash run.sh mysql       # 仅 MySQL 全命令 + 别名/选项（不依赖 OB）
#   bash run.sh ob          # 仅 MySQL×OB 跨引擎异常 + 深度对比
#   bash run.sh summary     # 仅汇总已有结果
#   bash run.sh clean       # 清理 results/ 下的运行产物
#   bash run.sh <case.sh>   # 运行指定用例脚本
set -uo pipefail
SUITE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091
source "$SUITE_DIR/config.sh"

MODE="${1:-all}"
LOG="$WORK/run_${MODE}.log"

summary() {
  echo ""
  echo "=================== 汇总 ==================="
  printf '%-40s %8s %8s %10s\n' "结果文件" "用例数" "PANIC" "预期不符"
  local bad=0 f stat n p m
  for f in "$WORK"/results_*.tsv; do
    [ -f "$f" ] || continue
    stat=$(awk -F'\t' 'NR>1{n++; if($5=="PANIC")p++; w=substr($3,5,1); if(w!="" && $4!=w)m++} END{printf "%d\t%d\t%d", n, p+0, m+0}' "$f")
    IFS=$'\t' read -r n p m <<< "$stat"
    printf '%-40s %8s %8s %10s\n' "$(basename "$f")" "$n" "$p" "$m"
    bad=$((bad + p + m))
  done
  echo "============================================"
  if [ "$bad" -eq 0 ]; then
    echo "结论: 全部通过（0 panic，0 预期不符）"
  else
    echo "结论: 存在 $bad 处异常，请检查 $WORK 下的 .out 文件"
    return 1
  fi
}

run_case() {
  local script="$1"
  echo ""
  echo "################ $(basename "$script") ################"
  bash "$script" 2>&1 | tee -a "$LOG"
  return "${PIPESTATUS[0]}"
}

: > "$LOG"
case "$MODE" in
  all)
    bash "$SUITE_DIR/setup.sh" 2>&1 | tee -a "$LOG" || exit 1
    run_case "$SUITE_DIR/cases/01_mysql_all_commands.sh" || exit 1
    run_case "$SUITE_DIR/cases/02_mysql_aliases_options.sh" || exit 1
    run_case "$SUITE_DIR/cases/03_mysql_ob_exception.sh" || exit 1
    run_case "$SUITE_DIR/cases/04_mysql_ob_deep.sh" || exit 1
    summary
    ;;
  mysql)
    bash "$SUITE_DIR/setup.sh" --mysql-only 2>&1 | tee -a "$LOG" || exit 1
    run_case "$SUITE_DIR/cases/01_mysql_all_commands.sh" || exit 1
    run_case "$SUITE_DIR/cases/02_mysql_aliases_options.sh" || exit 1
    summary
    ;;
  ob)
    bash "$SUITE_DIR/setup.sh" 2>&1 | tee -a "$LOG" || exit 1
    run_case "$SUITE_DIR/cases/03_mysql_ob_exception.sh" || exit 1
    run_case "$SUITE_DIR/cases/04_mysql_ob_deep.sh" || exit 1
    summary
    ;;
  summary)
    summary
    ;;
  clean)
    find "$WORK" -mindepth 1 -maxdepth 1 -exec rm -rf {} +
    mkdir -p "$OUTDIR"
    echo "已清理 $WORK（保留目录）"
    ;;
  *)
    if [ -f "$SUITE_DIR/cases/$MODE" ]; then
      run_case "$SUITE_DIR/cases/$MODE"
      summary
    elif [ -f "$MODE" ]; then
      run_case "$MODE"
      summary
    else
      echo "未知模式或脚本: $MODE" >&2
      echo "可选: all | mysql | ob | summary | cases/ 下的脚本名" >&2
      exit 2
    fi
    ;;
esac
