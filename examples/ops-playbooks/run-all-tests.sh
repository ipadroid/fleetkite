#!/usr/bin/env bash
# ==============================================================================
# FleetKite 运维场景剧本套件一键自动化测试与验证驱动
# ==============================================================================
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"
BIN="${ROOT_DIR}/fleetkite"

if [[ ! -x "$BIN" ]]; then
  echo "正在构建 FleetKite 二进制文件..."
  (cd "$ROOT_DIR" && go build -o ./fleetkite ./cmd)
fi

echo "================================================================================"
echo " FleetKite 运维工程师常用操作剧本集成测试套件"
echo "================================================================================"

PLAYBOOKS=(
  "01-system-inspection.yml"
  "02-security-baseline.yml"
  "03-app-deployment-lifecycle.yml"
  "04-cross-platform-provisioning.yml"
  "05-resilience-and-rollback.yml"
  "06-rolling-maintenance-cluster.yml"
)

TOTAL=${#PLAYBOOKS[@]}
PASSED=0
FAILED=0
declare -a RESULTS=()

echo "阶段 1: 离线严格语法校验 (fleetkite validate --strict)"
for pb in "${PLAYBOOKS[@]}" "99-cleanup.yml"; do
  pb_path="${SCRIPT_DIR}/${pb}"
  if "$BIN" validate --config "$pb_path" --strict >/dev/null 2>&1; then
    echo "  [PASS] 语法检查: ${pb}"
  else
    echo "  [FAIL] 语法检查未通过: ${pb}"
    exit 1
  fi
done
echo "所有剧本语法检查 100% 通过！"
echo ""

echo "阶段 2: 目标主机真机在线执行测试 (Ubuntu Noble + Rocky Linux 10)"
for pb in "${PLAYBOOKS[@]}"; do
  pb_path="${SCRIPT_DIR}/${pb}"
  echo "--------------------------------------------------------------------------------"
  echo ">>> 正在执行剧本: ${pb}"
  echo "--------------------------------------------------------------------------------"

  START_TIME=$(date +%s)
  if "$BIN" run --config "$pb_path"; then
    END_TIME=$(date +%s)
    DURATION=$((END_TIME - START_TIME))
    RESULTS+=("${pb} | SUCCESS | ${DURATION}s")
    PASSED=$((PASSED + 1))
    echo ">>> [SUCCESS] 剧本 ${pb} 执行成功 (耗时: ${DURATION}s)"
  else
    END_TIME=$(date +%s)
    DURATION=$((END_TIME - START_TIME))
    RESULTS+=("${pb} | FAILED | ${DURATION}s")
    FAILED=$((FAILED + 1))
    echo ">>> [FAILED] 剧本 ${pb} 执行失败！"
  fi
  echo ""
done

echo "阶段 3: 执行自动化现场复原与资源清理 (99-cleanup.yml)"
"$BIN" run --config "${SCRIPT_DIR}/99-cleanup.yml" >/dev/null 2>&1 || true
echo "测试环境现场清理复原完成。"
echo ""

echo "================================================================================"
echo " 执行测试总结报告"
echo "================================================================================"
printf "%-38s | %-10s | %-8s\n" "剧本名称" "状态" "耗时"
echo "--------------------------------------------------------------------------------"
for res in "${RESULTS[@]}"; do
  IFS="|" read -r name status dur <<< "$res"
  printf "%-38s | %-10s | %-8s\n" "$(echo "$name" | xargs)" "$(echo "$status" | xargs)" "$(echo "$dur" | xargs)"
done
echo "================================================================================"
echo "总计运行: ${TOTAL} 个剧本 | 成功: ${PASSED} | 失败: ${FAILED}"
if [[ "$FAILED" -eq 0 ]]; then
  echo " 结论: 全部运维场景剧本测试通过！FleetKite 各模块功能运行正常！"
  exit 0
else
  echo " 结论: 部分剧本执行未通过，请检查错误日志！"
  exit 1
fi
