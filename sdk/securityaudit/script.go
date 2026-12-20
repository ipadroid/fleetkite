package securityaudit

import (
	"slices"
	"strings"
)

type auditCheckSnippet struct {
	id       string
	taskName string
	script   string
}

const auditMetaSnippet = `echo "===FK_AUDIT:meta==="
echo "HOSTNAME=$(hostname 2>/dev/null || uname -n 2>/dev/null || echo unknown)"
if [ -r /etc/os-release ]; then
  grep -E "^(PRETTY_NAME|NAME|VERSION_ID)=" /etc/os-release 2>/dev/null || true
else
  echo "PRETTY_NAME=$(uname -srm 2>/dev/null || echo Linux)"
fi
echo "NPROC=$(nproc 2>/dev/null || getconf _NPROCESSORS_ONLN 2>/dev/null || echo 1)"`

var builtinAuditSnippets = []auditCheckSnippet{
	{
		id:       FindingSSHConfig,
		taskName: "采集 SSH 服务安全配置 (ssh_config)",
		script: `echo "===FK_AUDIT:ssh_config==="
echo "SSHD_CONFIG_SCOPE=config_text"
if [ -e /etc/ssh/sshd_config ]; then
  if [ -f /etc/ssh/sshd_config ] && [ -r /etc/ssh/sshd_config ]; then
    echo "SSHD_CONFIG_READABLE=true"
    grep -iE "^[[:space:]]*(PermitRootLogin|PasswordAuthentication|PermitEmptyPasswords|Port)[[:space:]]+" /etc/ssh/sshd_config 2>/dev/null || true
  else
    echo "SSHD_CONFIG_READABLE=false"
    echo "SSHD_UNREADABLE"
  fi
else
  echo "SSHD_CONFIG_READABLE=false"
  echo "SSHD_MISSING"
fi
if [ -d /etc/ssh/sshd_config.d ]; then
  if [ -r /etc/ssh/sshd_config.d ] && [ -x /etc/ssh/sshd_config.d ]; then
    for f in /etc/ssh/sshd_config.d/*.conf; do
      [ -e "$f" ] || continue
      if [ -f "$f" ] && [ -r "$f" ]; then
        echo "SSHD_DROPIN_READABLE=true"
        grep -iE "^[[:space:]]*(PermitRootLogin|PasswordAuthentication|PermitEmptyPasswords|Port)[[:space:]]+" "$f" 2>/dev/null || true
      else
        echo "SSHD_DROPIN_UNREADABLE"
      fi
    done
  else
    echo "SSHD_DROPIN_DIR_UNREADABLE"
  fi
fi
ak_user="UNREADABLE"
if [ -n "${HOME:-}" ]; then
  if [ -f "$HOME/.ssh/authorized_keys" ] && [ -r "$HOME/.ssh/authorized_keys" ]; then
    ak_user=$(grep -E "^[[:space:]]*(ssh-|ecdsa-|sk-)" "$HOME/.ssh/authorized_keys" 2>/dev/null | wc -l | tr -d " ")
  elif [ ! -e "$HOME/.ssh/authorized_keys" ]; then
    if [ -d "$HOME/.ssh" ]; then
      if [ -r "$HOME/.ssh" ] && [ -x "$HOME/.ssh" ]; then
        ak_user=0
      fi
    elif [ -r "$HOME" ] && [ -x "$HOME" ]; then
      ak_user=0
    fi
  fi
fi
ak_root="UNREADABLE"
if [ -f /root/.ssh/authorized_keys ] && [ -r /root/.ssh/authorized_keys ]; then
  ak_root=$(grep -E "^[[:space:]]*(ssh-|ecdsa-|sk-)" /root/.ssh/authorized_keys 2>/dev/null | wc -l | tr -d " ")
elif [ ! -e /root/.ssh/authorized_keys ]; then
  if [ -d /root/.ssh ]; then
    if [ -r /root/.ssh ] && [ -x /root/.ssh ]; then
      ak_root=0
    fi
  elif [ -r /root ] && [ -x /root ]; then
    ak_root=0
  fi
fi
echo "AUTHORIZED_KEYS_USER=$ak_user"
echo "AUTHORIZED_KEYS_ROOT=$ak_root"`,
	},
	{
		id:       FindingSSHBruteforce,
		taskName: "采集 SSH 暴力破解与认证失败日志 (ssh_bruteforce)",
		script: `echo "===FK_AUDIT:ssh_bruteforce==="
auth_source=""
auth_lines=""
auth_window=""
if command -v journalctl >/dev/null 2>&1; then
  if command -v timeout >/dev/null 2>&1; then
    jout=$(timeout 4 journalctl -u ssh -u sshd --since "24 hours ago" --no-pager 2>&1)
    jrc=$?
    if [ "$jrc" -eq 124 ] || [ "$jrc" -eq 137 ]; then
      echo "JOURNALCTL_STATUS=timeout"
      echo "JOURNALCTL_RC=$jrc"
    elif [ "$jrc" -ne 0 ]; then
      echo "JOURNALCTL_STATUS=error"
      echo "JOURNALCTL_RC=$jrc"
    elif printf "%s" "$jout" | grep -qiE "not seeing messages|Insufficient permissions|No journal files"; then
      echo "JOURNALCTL_STATUS=unavailable"
      echo "JOURNALCTL_RC=0"
    else
      echo "JOURNALCTL_STATUS=ok"
      echo "JOURNALCTL_RC=0"
      auth_source="journalctl"
      auth_window="journalctl:24h"
      auth_lines=$(printf "%s\n" "$jout" | grep -E "Failed password|Invalid user" 2>/dev/null || true)
    fi
  else
    echo "JOURNALCTL_STATUS=timeout_unavailable"
  fi
else
  echo "JOURNALCTL_STATUS=not_installed"
fi
if [ -z "$auth_source" ]; then
  for f in /var/log/auth.log /var/log/secure; do
    if [ -r "$f" ] && [ -f "$f" ]; then
      tailout=$(tail -n 5000 "$f" 2>/dev/null)
      trc=$?
      if [ "$trc" -eq 0 ]; then
        auth_source="$f"
        auth_window="tail:5000-lines"
        auth_lines=$(printf "%s\n" "$tailout" | grep -E "Failed password|Invalid user" 2>/dev/null || true)
        break
      else
        echo "LOGFILE_STATUS=read_error"
      fi
    fi
  done
fi
if [ -z "$auth_source" ]; then
  echo "COLLECT_STATUS=unreadable"
  echo "UNREADABLE"
else
  echo "SOURCE=$auth_source"
  if [ "$auth_window" = "journalctl:24h" ]; then
    echo "WINDOW=journalctl:24h"
  else
    echo "SAMPLE=tail:5000-lines"
  fi
  if [ -z "$auth_lines" ]; then
    echo "TOTAL_FAILED=0"
    echo "DETAIL_SHOWN=0"
  else
    cnt=$(printf "%s\n" "$auth_lines" | wc -l | tr -d " ")
    echo "TOTAL_FAILED=$cnt"
    shown=$(printf "%s\n" "$auth_lines" | tail -n 500)
    shown_cnt=$(printf "%s\n" "$shown" | wc -l | tr -d " ")
    echo "DETAIL_SHOWN=$shown_cnt"
    printf "%s\n" "$shown"
  fi
fi`,
	},
	{
		id:       FindingExposedPorts,
		taskName: "采集全网卡监听端口暴露情况 (exposed_ports)",
		script: `echo "===FK_AUDIT:exposed_ports==="
if command -v ss >/dev/null 2>&1; then
  ss_out=$(ss -tulnp 2>/dev/null)
  ss_rc=$?
  if [ "$ss_rc" -ne 0 ] || [ -z "$ss_out" ]; then
    ss_out=$(ss -tuln 2>/dev/null)
    ss_rc=$?
  fi
  if [ "$ss_rc" -eq 0 ] && [ -n "$ss_out" ]; then
    printf "%s\n" "$ss_out"
    echo "SOURCE=ss"
  elif command -v netstat >/dev/null 2>&1; then
    netstat_out=$(netstat -tuln 2>/dev/null)
    netstat_rc=$?
    if [ "$netstat_rc" -eq 0 ] && [ -n "$netstat_out" ]; then
      printf "%s\n" "$netstat_out"
      echo "SOURCE=netstat"
    else
      echo "COMMAND_FAILED=netstat"
    fi
  else
    echo "COMMAND_FAILED=ss"
  fi
elif command -v netstat >/dev/null 2>&1; then
  netstat_out=$(netstat -tuln 2>/dev/null)
  netstat_rc=$?
  if [ "$netstat_rc" -eq 0 ] && [ -n "$netstat_out" ]; then
    printf "%s\n" "$netstat_out"
    echo "SOURCE=netstat"
  else
    echo "COMMAND_FAILED=netstat"
  fi
else
  echo "UNAVAILABLE"
fi`,
	},
	{
		id:       FindingFirewallFail2ban,
		taskName: "采集主机防火墙与 Fail2Ban 状态 (firewall_fail2ban)",
		script: `echo "===FK_AUDIT:firewall_fail2ban==="
if command -v ufw >/dev/null 2>&1; then
  ufw_out=$(ufw status 2>&1)
  ufw_rc=$?
  ufw_out=$(printf "%s" "$ufw_out" | tr "\n" ";")
  echo "UFW_OUT=$ufw_out"
  echo "UFW_RC=$ufw_rc"
else
  echo "UFW_OUT=NOT_INSTALLED"
fi
if command -v firewall-cmd >/dev/null 2>&1; then
  fwd_out=$(firewall-cmd --state 2>&1)
  fwd_rc=$?
  fwd_out=$(printf "%s" "$fwd_out" | tr "\n" ";")
  echo "FIREWALLD_OUT=$fwd_out"
  echo "FIREWALLD_RC=$fwd_rc"
else
  echo "FIREWALLD_OUT=NOT_INSTALLED"
fi
for svc in ufw firewalld nftables fail2ban; do
  if command -v systemctl >/dev/null 2>&1; then
    st=$(systemctl is-active "$svc" 2>/dev/null || true)
  else
    st="unknown"
  fi
  [ -z "$st" ] && st="unknown"
  echo "SVC_${svc}=$st"
done
if command -v pgrep >/dev/null 2>&1; then
  pgrep -x fail2ban-server >/dev/null 2>&1
  pg_rc=$?
  if [ "$pg_rc" -eq 0 ]; then
    echo "FAIL2BAN_PROC=running"
  elif [ "$pg_rc" -eq 1 ]; then
    echo "FAIL2BAN_PROC=stopped"
  else
    echo "FAIL2BAN_PROC=unknown"
  fi
else
  echo "FAIL2BAN_PROC=unknown"
fi`,
	},
	{
		id:       FindingPrivilegedAccounts,
		taskName: "采集特权账号与 Sudo 配置 (privileged_accounts)",
		script: `echo "===FK_AUDIT:privileged_accounts==="
if [ -r /etc/passwd ]; then
  uid0=$(awk -F: "\$3 == 0 {print \$1}" /etc/passwd 2>/dev/null | tr "\n" "," || true)
  if [ -n "$uid0" ]; then
    echo "UID0=$uid0"
    echo "UID0_STATUS=OK"
  else
    echo "UID0=UNREADABLE"
  fi
else
  echo "UID0=UNREADABLE"
fi
if command -v sudo >/dev/null 2>&1; then
  sudo_out=$(sudo -l -n 2>&1)
  sudo_rc=$?
  if [ "$sudo_rc" -eq 0 ]; then
    echo "SUDO_STATUS=OK"
    if printf "%s\n" "$sudo_out" | grep -qiE "NOPASSWD[[:space:]]*:"; then
      echo "SUDO_NOPASSWD=yes"
      if printf "%s\n" "$sudo_out" | grep -qiE "NOPASSWD[[:space:]]*:([[:space:]]*|.*[[:space:],])ALL([[:space:]]*,|[[:space:]]*$)"; then
        echo "SUDO_NOPASSWD_ALL=yes"
      else
        echo "SUDO_NOPASSWD_ALL=no"
      fi
    else
      echo "SUDO_NOPASSWD=no"
      echo "SUDO_NOPASSWD_ALL=no"
    fi
  elif printf "%s\n" "$sudo_out" | grep -qiE "password is required|terminal is required|no tty present|askpass|must have a tty"; then
    echo "SUDO_STATUS=PASSWORD_REQUIRED"
  elif printf "%s\n" "$sudo_out" | grep -qi "may not run sudo"; then
    echo "SUDO_STATUS=NOT_ALLOWED"
  else
    echo "SUDO_STATUS=UNREADABLE"
  fi
else
  echo "SUDO_STATUS=NOT_INSTALLED"
fi`,
	},
	{
		id:       FindingPersistenceCheck,
		taskName: "采集计划任务持久化与高 CPU 进程 (persistence_check)",
		script: `echo "===FK_AUDIT:persistence_check==="
if [ -e /etc/crontab ]; then
  if [ -r /etc/crontab ]; then
    cron_out=$(grep -vE "^[[:space:]]*(#|$)" /etc/crontab 2>/dev/null)
    cron_rc=$?
    if [ "$cron_rc" -eq 0 ] || [ "$cron_rc" -eq 1 ]; then
      echo "CRON_SOURCE=etc_crontab STATUS=OK"
      if [ -n "$cron_out" ]; then
        printf "%s\n" "$cron_out" | head -n 200
      fi
    else
      echo "CRON_SOURCE=etc_crontab STATUS=UNREADABLE"
    fi
  else
    echo "CRON_SOURCE=etc_crontab STATUS=UNREADABLE"
  fi
else
  echo "CRON_SOURCE=etc_crontab STATUS=ABSENT"
fi
for f in /etc/cron.d/*; do
  [ -f "$f" ] || continue
  if [ -r "$f" ]; then
    cron_out=$(grep -vE "^[[:space:]]*(#|$)" "$f" 2>/dev/null)
    cron_rc=$?
    if [ "$cron_rc" -eq 0 ] || [ "$cron_rc" -eq 1 ]; then
      echo "CRON_SOURCE=etc_cron_d STATUS=OK"
      if [ -n "$cron_out" ]; then
        printf "%s\n" "$cron_out" | head -n 200
      fi
    else
      echo "CRON_SOURCE=etc_cron_d STATUS=UNREADABLE"
    fi
  else
    echo "CRON_SOURCE=etc_cron_d STATUS=UNREADABLE"
  fi
done
if command -v crontab >/dev/null 2>&1; then
  cron_out=$(crontab -l 2>&1)
  cron_rc=$?
  if [ "$cron_rc" -eq 0 ]; then
    echo "CRON_SOURCE=user STATUS=OK"
    if [ -n "$cron_out" ]; then
      printf "%s\n" "$cron_out" | grep -vE "^[[:space:]]*(#|$)" | head -n 200 || true
    fi
  elif [ "$cron_rc" -eq 1 ] && printf "%s\n" "$cron_out" | grep -qiE "^no crontab for "; then
    echo "CRON_SOURCE=user STATUS=EMPTY"
  else
    echo "CRON_SOURCE=user STATUS=UNREADABLE"
  fi
else
  echo "CRON_SOURCE=user STATUS=NOT_INSTALLED"
fi
echo "---TOP_PROCS---"
if command -v ps >/dev/null 2>&1; then
  if proc_out=$(ps -eo pid,pcpu,comm --sort=-pcpu 2>/dev/null); then
    printf "%s\n" "$proc_out" | head -n 6
    echo "PROC_STATUS=OK"
  elif proc_out=$(ps -eo pid,pcpu,comm 2>/dev/null); then
    printf "%s\n" "$proc_out" | head -n 6
    echo "PROC_STATUS=OK"
  else
    echo "PROC_STATUS=UNREADABLE"
  fi
else
  echo "PROC_STATUS=NOT_INSTALLED"
fi`,
	},
	{
		id:       FindingSystemHealth,
		taskName: "采集磁盘容量、内存与系统负载 (system_health)",
		script: `echo "===FK_AUDIT:system_health==="
echo "---DF---"
if command -v df >/dev/null 2>&1; then
  df -P -T 2>/dev/null || df -P 2>/dev/null || echo "DF_UNAVAILABLE"
else
  echo "DF_UNAVAILABLE"
fi
echo "---MEM---"
if command -v free >/dev/null 2>&1; then
  free -m 2>/dev/null || echo "MEM_UNAVAILABLE"
else
  echo "MEM_UNAVAILABLE"
fi
echo "---LOAD---"
if [ -r /proc/loadavg ]; then
  cat /proc/loadavg 2>/dev/null || uptime 2>/dev/null || echo "LOAD_UNAVAILABLE"
else
  uptime 2>/dev/null || echo "LOAD_UNAVAILABLE"
fi`,
	},
	{
		id:       FindingPendingUpdates,
		taskName: "采集系统待修复安全更新 (pending_updates)",
		script: `echo "===FK_AUDIT:pending_updates==="
if [ -r /var/lib/update-notifier/updates-available ]; then
  content=$(cat /var/lib/update-notifier/updates-available 2>/dev/null)
  if [ -n "$content" ]; then
    echo "SOURCE=update-notifier"
    printf "%s\n" "$content"
  else
    echo "UNAVAILABLE"
  fi
elif command -v apt-get >/dev/null 2>&1; then
  out=$(timeout 5 apt-get -s upgrade 2>/dev/null)
  rc=$?
  if [ "$rc" -eq 0 ]; then
    echo "SOURCE=apt"
    total=$(printf "%s\n" "$out" | grep -E "^Inst " | wc -l | tr -d " ")
    sec=$(printf "%s\n" "$out" | grep -E "^Inst " | grep -i "security" | wc -l | tr -d " ")
    echo "TOTAL=$total"
    echo "SECURITY=$sec"
  else
    echo "UNAVAILABLE"
  fi
elif command -v dnf >/dev/null 2>&1; then
  all_out=$(timeout 5 dnf -C check-update -q 2>/dev/null)
  all_rc=$?
  if [ "$all_rc" -eq 0 ] || [ "$all_rc" -eq 100 ]; then
    sec_out=$(timeout 5 dnf -C check-update --security -q 2>/dev/null)
    sec_rc=$?
    total=$(printf "%s\n" "$all_out" | grep -E "^[^[:space:]]+[[:space:]]+[^[:space:]]+[[:space:]]+[^[:space:]]+" | wc -l | tr -d " ")
    echo "SOURCE=dnf"
    echo "TOTAL=$total"
    if [ "$sec_rc" -eq 0 ] || [ "$sec_rc" -eq 100 ]; then
      sec=$(printf "%s\n" "$sec_out" | grep -E "^[^[:space:]]+[[:space:]]+[^[:space:]]+[[:space:]]+[^[:space:]]+" | wc -l | tr -d " ")
      echo "SECURITY=$sec"
    else
      echo "SECURITY=UNAVAILABLE"
    fi
  else
    echo "UNAVAILABLE"
  fi
elif command -v yum >/dev/null 2>&1; then
  all_out=$(timeout 5 yum -C check-update -q 2>/dev/null)
  all_rc=$?
  if [ "$all_rc" -eq 0 ] || [ "$all_rc" -eq 100 ]; then
    sec_out=$(timeout 5 yum -C check-update --security -q 2>/dev/null)
    sec_rc=$?
    total=$(printf "%s\n" "$all_out" | grep -E "^[^[:space:]]+[[:space:]]+[^[:space:]]+[[:space:]]+[^[:space:]]+" | wc -l | tr -d " ")
    echo "SOURCE=yum"
    echo "TOTAL=$total"
    if [ "$sec_rc" -eq 0 ] || [ "$sec_rc" -eq 100 ]; then
      sec=$(printf "%s\n" "$sec_out" | grep -E "^[^[:space:]]+[[:space:]]+[^[:space:]]+[[:space:]]+[^[:space:]]+" | wc -l | tr -d " ")
      echo "SECURITY=$sec"
    else
      echo "SECURITY=UNAVAILABLE"
    fi
  else
    echo "UNAVAILABLE"
  fi
else
  echo "UNAVAILABLE"
fi`,
	},
}

// BuildCollectScript 返回硬编码的 POSIX sh 固定只读采集脚本。
// 严禁拼接任何用户输入；严禁修改远端文件；严禁读取私钥正文、公钥正文或 /etc/shadow 哈希。
func BuildCollectScript() string {
	return BuildCollectScriptWithPolicy(DefaultAuditPolicy())
}

// BuildCollectScriptWithPolicy selects fixed snippets, never interpolating policy values.
func BuildCollectScriptWithPolicy(policy AuditPolicy) string {
	var b strings.Builder
	b.WriteString("sh -c '\n")
	b.WriteString(auditMetaSnippet)
	b.WriteString("\n\n")
	for _, item := range builtinAuditSnippets {
		if slices.Contains(policy.DisabledChecks, item.id) {
			continue
		}
		b.WriteString(item.script)
		b.WriteString("\n\n")
	}
	b.WriteString("echo \"===FK_AUDIT:end===\"\n'")
	return b.String()
}
