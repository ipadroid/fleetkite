package securityaudit

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	stdCheckFilePermissions = "file_permissions"
	stdCheckAccountPolicy   = "account_policy"
	stdCheckMandatoryAccess = "mandatory_access"
	stdCheckAuditLogging    = "audit_logging"
)

const standardSecurityScriptHeader = "LC_ALL=C\nexport LC_ALL\n\n"

const stdFilePermissionsScript = `fp_stat() {
  fp_p=$1
  fp_meta=""
  if command -v stat >/dev/null 2>&1; then
    fp_meta=$(stat -L -c '%u:%g:%a' "$fp_p" 2>/dev/null) || fp_meta=""
  fi
  if [ -z "$fp_meta" ]; then
    return 1
  fi
  fp_uid=${fp_meta%%:*}
  fp_rest=${fp_meta#*:}
  fp_gid=${fp_rest%%:*}
  fp_mode=${fp_rest#*:}
  case "$fp_uid" in ''|*[!0-9]*) return 1 ;; esac
  case "$fp_gid" in ''|*[!0-9]*) return 1 ;; esac
  case "$fp_mode" in ''|*[!0-9]*) return 1 ;; esac
  [ ${#fp_uid} -le 10 ] || return 1
  [ ${#fp_gid} -le 10 ] || return 1
  [ ${#fp_mode} -le 4 ] || return 1
  return 0
}

fp_emit_fixed() {
  fp_label=$1
  fp_path=$2
  if [ ! -e "$fp_path" ] && [ ! -L "$fp_path" ]; then
    fp_parent=${fp_path%/*}
    fp_blocked=0
    while [ -n "$fp_parent" ] && [ "$fp_parent" != "/" ]; do
      if [ -e "$fp_parent" ]; then
        if [ ! -r "$fp_parent" ] || [ ! -x "$fp_parent" ]; then
          fp_blocked=1
        fi
        break
      fi
      fp_parent=${fp_parent%/*}
    done
    if [ "$fp_blocked" -eq 1 ]; then
      printf 'FP_ITEM=%s\nFP_STATE=UNREADABLE\n' "$fp_label"
    else
      printf 'FP_ITEM=%s\nFP_STATE=ABSENT\n' "$fp_label"
    fi
    return 0
  fi
  if fp_stat "$fp_path"; then
    printf 'FP_ITEM=%s\nFP_STATE=OK\nFP_UID=%s\nFP_GID=%s\nFP_MODE=%s\n' "$fp_label" "$fp_uid" "$fp_gid" "$fp_mode"
  else
    printf 'FP_ITEM=%s\nFP_STATE=UNREADABLE\n' "$fp_label"
  fi
}

fp_emit_scan() {
  fp_type=$1
  fp_path=$2
  if fp_stat "$fp_path"; then
    printf 'FP_SCAN_ITEM=%s\nFP_SCAN_STATE=OK\nFP_SCAN_UID=%s\nFP_SCAN_GID=%s\nFP_SCAN_MODE=%s\n' "$fp_type" "$fp_uid" "$fp_gid" "$fp_mode"
  else
    printf 'FP_SCAN_ITEM=%s\nFP_SCAN_STATE=UNREADABLE\n' "$fp_type"
  fi
}

fp_emit_fixed passwd /etc/passwd
fp_emit_fixed group /etc/group
fp_emit_fixed shadow /etc/shadow
fp_emit_fixed gshadow /etc/gshadow
fp_emit_fixed sudoers /etc/sudoers
fp_emit_fixed sshd_config /etc/ssh/sshd_config
fp_emit_fixed crontab /etc/crontab
fp_emit_fixed sudoers_dir /etc/sudoers.d
fp_emit_fixed ssh_dir /etc/ssh
fp_emit_fixed root_ssh_dir /root/.ssh
fp_emit_fixed root_authorized_keys /root/.ssh/authorized_keys
fp_emit_fixed ssl_private /etc/ssl/private
fp_emit_fixed cron_d /etc/cron.d

if [ -d /etc/sudoers.d ]; then
  if [ -r /etc/sudoers.d ] && [ -x /etc/sudoers.d ]; then
    printf 'FP_SCAN_SUDOERS_DIR=OK\n'
    for fp_f in /etc/sudoers.d/*; do
      if [ -e "$fp_f" ] || [ -L "$fp_f" ]; then
        fp_emit_scan sudoers_file "$fp_f"
      fi
    done
  else
    printf 'FP_SCAN_SUDOERS_DIR=UNREADABLE\n'
  fi
fi

if [ -d /etc/cron.d ]; then
  if [ -r /etc/cron.d ] && [ -x /etc/cron.d ]; then
    printf 'FP_SCAN_CRON_DIR=OK\n'
    for fp_f in /etc/cron.d/*; do
      if [ -e "$fp_f" ] || [ -L "$fp_f" ]; then
        fp_emit_scan cron_file "$fp_f"
      fi
    done
  else
    printf 'FP_SCAN_CRON_DIR=UNREADABLE\n'
  fi
fi

if [ -d /etc/ssh ]; then
  if [ -r /etc/ssh ] && [ -x /etc/ssh ]; then
    printf 'FP_SCAN_SSH_KEYS_DIR=OK\n'
    for fp_f in /etc/ssh/ssh_host_*_key; do
      if [ -e "$fp_f" ] || [ -L "$fp_f" ]; then
        fp_emit_scan ssh_host_key "$fp_f"
      fi
    done
  else
    printf 'FP_SCAN_SSH_KEYS_DIR=UNREADABLE\n'
  fi
fi

printf 'FP_DONE=1\n'
`

const stdAccountPolicyScript = `ap_isdigits() {
  [ -n "$1" ] || return 1
  case "$1" in *[!0-9]*) return 1 ;; esac
  [ ${#1} -le 9 ]
}

ap_isint() {
  ap_t=$1
  case "$ap_t" in -*) ap_t=${ap_t#-} ;; esac
  [ -n "$ap_t" ] || return 1
  case "$ap_t" in *[!0-9]*) return 1 ;; esac
  [ ${#ap_t} -le 9 ]
}

ap_parse_login_defs() {
  set -f
  while IFS= read -r ap_line || [ -n "$ap_line" ]; do
    set -- $ap_line
    [ $# -ge 1 ] || continue
    case "$1" in '#'*) continue ;; esac
    ap_k=""
    ap_v=""
    for ap_tok in "$@"; do
      case "$ap_tok" in '#'*) break ;; esac
      if [ -z "$ap_k" ]; then
        case "$ap_tok" in
          *=*) ap_k=${ap_tok%%=*}; ap_v=${ap_tok#*=} ;;
          *) ap_k=$ap_tok ;;
        esac
      elif [ -z "$ap_v" ]; then
        ap_v=$ap_tok
        break
      fi
    done
    case "$ap_k" in
      PASS_MAX_DAYS)
        if ap_isdigits "$ap_v"; then ap_pass_max=$ap_v; else ap_pass_max=INVALID; fi ;;
      PASS_MIN_DAYS)
        if ap_isdigits "$ap_v"; then ap_pass_min=$ap_v; else ap_pass_min=INVALID; fi ;;
      PASS_WARN_AGE)
        if ap_isdigits "$ap_v"; then ap_pass_warn=$ap_v; else ap_pass_warn=INVALID; fi ;;
    esac
  done < "$1"
  set +f
}

ap_parse_useradd() {
  set -f
  while IFS= read -r ap_line || [ -n "$ap_line" ]; do
    set -- $ap_line
    [ $# -ge 1 ] || continue
    case "$1" in '#'*) continue ;; esac
    ap_k=""
    ap_v=""
    for ap_tok in "$@"; do
      case "$ap_tok" in '#'*) break ;; esac
      case "$ap_tok" in '=') continue ;; esac
      if [ -z "$ap_k" ]; then
        case "$ap_tok" in
          *=*) ap_k=${ap_tok%%=*}; ap_v=${ap_tok#*=} ;;
          *) ap_k=$ap_tok ;;
        esac
      elif [ -z "$ap_v" ]; then
        ap_v=$ap_tok
        break
      fi
    done
    if [ "$ap_k" = "INACTIVE" ]; then
      if ap_isint "$ap_v"; then ap_useradd_inactive=$ap_v; else ap_useradd_inactive=INVALID; fi
    fi
  done < "$1"
  set +f
}

ap_parse_pam() {
  set -f
  while IFS= read -r ap_line || [ -n "$ap_line" ]; do
    set -- $ap_line
    [ $# -ge 1 ] || continue
    case "$1" in '#'*) continue ;; esac
    ap_seen=0
    for ap_tok in "$@"; do
      case "$ap_tok" in '#'*) break ;; esac
      case "$ap_tok" in
        *pam_faillock.so*|*pam_tally2.so*) ap_seen=1 ;;
      esac
    done
    [ "$ap_seen" -eq 1 ] || continue
    ap_pam_lock=yes
    for ap_tok in "$@"; do
      case "$ap_tok" in '#'*) break ;; esac
      case "$ap_tok" in
        deny=*)
          ap_v=${ap_tok#deny=}
          if ap_isdigits "$ap_v"; then ap_pam_deny=$ap_v; else ap_pam_deny=INVALID; fi ;;
        unlock_time=*)
          ap_v=${ap_tok#unlock_time=}
          if ap_isdigits "$ap_v"; then ap_pam_unlock=$ap_v; else ap_pam_unlock=INVALID; fi ;;
      esac
    done
  done < "$1"
  set +f
}

ap_parse_faillock() {
  set -f
  while IFS= read -r ap_line || [ -n "$ap_line" ]; do
    set -- $ap_line
    [ $# -ge 1 ] || continue
    case "$1" in '#'*) continue ;; esac
    ap_k=""
    ap_v=""
    for ap_tok in "$@"; do
      case "$ap_tok" in '#'*) break ;; esac
      case "$ap_tok" in '=') continue ;; esac
      if [ -z "$ap_k" ]; then
        case "$ap_tok" in
          *=*) ap_k=${ap_tok%%=*}; ap_v=${ap_tok#*=} ;;
          *) ap_k=$ap_tok ;;
        esac
      elif [ -z "$ap_v" ]; then
        ap_v=$ap_tok
        break
      fi
    done
    case "$ap_k" in
      deny)
        if ap_isdigits "$ap_v"; then ap_faillock_deny=$ap_v; else ap_faillock_deny=INVALID; fi ;;
      unlock_time)
        if ap_isdigits "$ap_v"; then ap_faillock_unlock=$ap_v; else ap_faillock_unlock=INVALID; fi ;;
    esac
  done < "$1"
  set +f
}

ap_parse_tmout() {
  set -f
  while IFS= read -r ap_line || [ -n "$ap_line" ]; do
    set -- $ap_line
    [ $# -ge 1 ] || continue
    case "$1" in '#'*) continue ;; esac
    for ap_tok in "$@"; do
      case "$ap_tok" in '#'*) break ;; esac
      case "$ap_tok" in
        TMOUT=*)
          ap_v=${ap_tok#TMOUT=}
          while :; do
            case "$ap_v" in *';') ap_v=${ap_v%';'} ;; *) break ;; esac
          done
          case "$ap_v" in
            \"*\") ap_v=${ap_v#\"}; ap_v=${ap_v%\"} ;;
            \'*\') ap_v=${ap_v#\'}; ap_v=${ap_v%\'} ;;
          esac
          if ap_isdigits "$ap_v"; then ap_tmout=$ap_v; else ap_tmout=INVALID; fi ;;
      esac
    done
  done < "$1"
  set +f
}

ap_login_state=ABSENT
ap_pass_max=UNSET
ap_pass_min=UNSET
ap_pass_warn=UNSET
if [ -e /etc/login.defs ]; then
  if [ -r /etc/login.defs ]; then
    ap_login_state=OK
    ap_parse_login_defs /etc/login.defs
  else
    ap_login_state=UNREADABLE
  fi
fi

ap_useradd_state=ABSENT
ap_useradd_inactive=UNSET
if [ -e /etc/default/useradd ]; then
  if [ -r /etc/default/useradd ]; then
    ap_useradd_state=OK
    ap_parse_useradd /etc/default/useradd
  else
    ap_useradd_state=UNREADABLE
  fi
fi

ap_pam_state=ABSENT
ap_pam_lock=no
ap_pam_deny=UNSET
ap_pam_unlock=UNSET
ap_pam_found=0
ap_pam_readable=0
ap_pam_unreadable=0
for ap_f in /etc/pam.d/common-auth /etc/pam.d/system-auth /etc/pam.d/password-auth /etc/pam.d/login /etc/pam.d/sshd; do
  if [ -e "$ap_f" ]; then
    ap_pam_found=1
    if [ -r "$ap_f" ]; then
      ap_pam_readable=$((ap_pam_readable+1))
      ap_parse_pam "$ap_f"
    else
      ap_pam_unreadable=$((ap_pam_unreadable+1))
    fi
  fi
done
if [ "$ap_pam_found" -eq 0 ]; then
  ap_pam_state=ABSENT
elif [ "$ap_pam_readable" -eq 0 ]; then
  ap_pam_state=UNREADABLE
elif [ "$ap_pam_unreadable" -gt 0 ] && [ "$ap_pam_lock" != "yes" ]; then
  ap_pam_state=UNREADABLE
else
  ap_pam_state=OK
fi

ap_faillock_state=ABSENT
ap_faillock_deny=UNSET
ap_faillock_unlock=UNSET
if [ -e /etc/security/faillock.conf ]; then
  if [ -r /etc/security/faillock.conf ]; then
    ap_faillock_state=OK
    ap_parse_faillock /etc/security/faillock.conf
  else
    ap_faillock_state=UNREADABLE
  fi
fi

ap_tmout_state=ABSENT
ap_tmout=UNSET
ap_tmout_any=0
ap_tmout_unreadable=0
for ap_f in /etc/profile /etc/bash.bashrc /etc/bashrc; do
  if [ -e "$ap_f" ]; then
    ap_tmout_any=1
    if [ -r "$ap_f" ]; then
      ap_parse_tmout "$ap_f"
    else
      ap_tmout_unreadable=$((ap_tmout_unreadable+1))
    fi
  fi
done
if [ -d /etc/profile.d ]; then
  if [ -r /etc/profile.d ] && [ -x /etc/profile.d ]; then
    for ap_f in /etc/profile.d/*.sh; do
      if [ -e "$ap_f" ]; then
        ap_tmout_any=1
        if [ -r "$ap_f" ]; then
          ap_parse_tmout "$ap_f"
        else
          ap_tmout_unreadable=$((ap_tmout_unreadable+1))
        fi
      fi
    done
  else
    ap_tmout_unreadable=$((ap_tmout_unreadable+1))
  fi
fi
if [ "$ap_tmout_unreadable" -gt 0 ]; then
  ap_tmout_state=UNREADABLE
elif [ "$ap_tmout_any" -eq 0 ]; then
  ap_tmout_state=ABSENT
else
  ap_tmout_state=OK
fi

printf 'AP_LOGIN_DEFS_STATE=%s\n' "$ap_login_state"
printf 'AP_PASS_MAX_DAYS=%s\n' "$ap_pass_max"
printf 'AP_PASS_MIN_DAYS=%s\n' "$ap_pass_min"
printf 'AP_PASS_WARN_AGE=%s\n' "$ap_pass_warn"
printf 'AP_USERADD_STATE=%s\n' "$ap_useradd_state"
printf 'AP_USERADD_INACTIVE=%s\n' "$ap_useradd_inactive"
printf 'AP_PAM_STATE=%s\n' "$ap_pam_state"
printf 'AP_PAM_LOCK=%s\n' "$ap_pam_lock"
printf 'AP_PAM_DENY=%s\n' "$ap_pam_deny"
printf 'AP_PAM_UNLOCK_TIME=%s\n' "$ap_pam_unlock"
printf 'AP_FAILLOCK_CONF_STATE=%s\n' "$ap_faillock_state"
printf 'AP_FAILLOCK_CONF_DENY=%s\n' "$ap_faillock_deny"
printf 'AP_FAILLOCK_CONF_UNLOCK=%s\n' "$ap_faillock_unlock"
printf 'AP_TMOUT_STATE=%s\n' "$ap_tmout_state"
printf 'AP_TMOUT=%s\n' "$ap_tmout"
printf 'AP_DONE=1\n'
`

const stdMandatoryAccessScript = `ma_sel_conf_state=ABSENT
ma_sel_conf=UNSET
if [ -e /etc/selinux/config ] || [ -L /etc/selinux/config ]; then
  if [ -r /etc/selinux/config ]; then
    ma_sel_conf_state=OK
    set -f
    while IFS= read -r ma_line || [ -n "$ma_line" ]; do
      set -- $ma_line
      [ $# -ge 1 ] || continue
      case "$1" in '#'*) continue ;; esac
      ma_k=""
      ma_v=""
      for ma_tok in "$@"; do
        case "$ma_tok" in '#'*) break ;; esac
        if [ -z "$ma_k" ]; then
          case "$ma_tok" in
            *=*) ma_k=${ma_tok%%=*}; ma_v=${ma_tok#*=} ;;
            *) ma_k=$ma_tok ;;
          esac
        elif [ -z "$ma_v" ]; then
          ma_v=$ma_tok
          break
        fi
      done
      if [ "$ma_k" = "SELINUX" ]; then
        case "$ma_v" in
          enforcing|Enforcing|ENFORCING) ma_sel_conf=enforcing ;;
          permissive|Permissive|PERMISSIVE) ma_sel_conf=permissive ;;
          disabled|Disabled|DISABLED) ma_sel_conf=disabled ;;
          *) ma_sel_conf=INVALID ;;
        esac
      fi
    done < /etc/selinux/config
    set +f
  else
    ma_sel_conf_state=UNREADABLE
  fi
fi

ma_sel_state=NOT_INSTALLED
if [ -e /sys/fs/selinux ] || [ -L /sys/fs/selinux ]; then
  if [ -e /sys/fs/selinux/enforce ] || [ -L /sys/fs/selinux/enforce ]; then
    if [ -r /sys/fs/selinux/enforce ]; then
      ma_ev=""
      IFS= read -r ma_ev < /sys/fs/selinux/enforce || ma_ev=""
      set -- $ma_ev
      ma_ev=${1:-}
      case "$ma_ev" in
        1) ma_sel_state=ENFORCING ;;
        0) ma_sel_state=PERMISSIVE ;;
        *) ma_sel_state=UNKNOWN ;;
      esac
    else
      ma_sel_state=UNKNOWN
    fi
  else
    ma_sel_state=UNKNOWN
  fi
elif [ "$ma_sel_conf_state" = "UNREADABLE" ]; then
  ma_sel_state=UNKNOWN
elif [ "$ma_sel_conf_state" = "OK" ]; then
  case "$ma_sel_conf" in
    disabled) ma_sel_state=DISABLED ;;
    enforcing|permissive) ma_sel_state=DISABLED ;;
    *) ma_sel_state=UNKNOWN ;;
  esac
elif [ ! -d /sys/fs ]; then
  ma_sel_state=UNKNOWN
else
  ma_sel_state=NOT_INSTALLED
fi

ma_aa_mode=NOT_INSTALLED
if [ -e /sys/module/apparmor/parameters/enabled ] || [ -L /sys/module/apparmor/parameters/enabled ]; then
  if [ -r /sys/module/apparmor/parameters/enabled ]; then
    ma_ev=""
    IFS= read -r ma_ev < /sys/module/apparmor/parameters/enabled || ma_ev=""
    set -- $ma_ev
    ma_ev=${1:-}
    case "$ma_ev" in
      Y|y|1) ma_aa_mode=ENABLED ;;
      N|n|0) ma_aa_mode=DISABLED ;;
      *) ma_aa_mode=UNKNOWN ;;
    esac
  else
    ma_aa_mode=UNKNOWN
  fi
elif [ -e /sys/kernel/security/apparmor ] || [ -L /sys/kernel/security/apparmor ]; then
  ma_aa_mode=UNKNOWN
elif [ -d /etc/apparmor.d ]; then
  ma_aa_mode=DISABLED
elif [ ! -d /sys/module ]; then
  ma_aa_mode=UNKNOWN
else
  ma_aa_mode=NOT_INSTALLED
fi

ma_aa_state=NOT_INSTALLED
case "$ma_aa_mode" in
  NOT_INSTALLED) ma_aa_state=NOT_INSTALLED ;;
  DISABLED) ma_aa_state=DISABLED ;;
  UNKNOWN) ma_aa_state=UNKNOWN ;;
  ENABLED)
    if [ -e /sys/kernel/security/apparmor/profiles ] || [ -L /sys/kernel/security/apparmor/profiles ]; then
      if [ -r /sys/kernel/security/apparmor/profiles ]; then
        ma_total=0
        ma_enforce=0
        ma_complain=0
        while IFS= read -r ma_line || [ -n "$ma_line" ]; do
          [ -n "$ma_line" ] || continue
          ma_total=$((ma_total+1))
          case "$ma_line" in
            *"(enforce)"*) ma_enforce=$((ma_enforce+1)) ;;
            *"(complain)"*) ma_complain=$((ma_complain+1)) ;;
          esac
        done < /sys/kernel/security/apparmor/profiles
        if [ "$ma_total" -eq 0 ]; then
          ma_aa_state=ENABLED_NO_PROFILES
        elif [ "$ma_enforce" -gt 0 ] && [ "$ma_complain" -gt 0 ]; then
          ma_aa_state=ENFORCING_COMPLAIN
        elif [ "$ma_enforce" -gt 0 ]; then
          ma_aa_state=ENFORCING
        elif [ "$ma_complain" -gt 0 ]; then
          ma_aa_state=COMPLAIN
        else
          ma_aa_state=UNKNOWN
        fi
      else
        ma_aa_state=ENABLED_UNCONFIRMED
      fi
    else
      ma_aa_state=ENABLED_UNCONFIRMED
    fi
    ;;
esac

printf 'MA_SELINUX_STATE=%s\n' "$ma_sel_state"
printf 'MA_APPARMOR_STATE=%s\n' "$ma_aa_state"
printf 'MA_DONE=1\n'
`

const stdAuditLoggingScript = `al_norm_action() {
  case "$1" in
    [Rr][Oo][Tt][Aa][Tt][Ee]) al_norm=ROTATE ;;
    [Kk][Ee][Ee][Pp]_[Ll][Oo][Gg][Ss]) al_norm=KEEP_LOGS ;;
    [Ss][Yy][Ss][Ll][Oo][Gg]) al_norm=SYSLOG ;;
    [Ss][Uu][Ss][Pp][Ee][Nn][Dd]) al_norm=SUSPEND ;;
    [Ii][Gg][Nn][Oo][Rr][Ee]) al_norm=IGNORE ;;
    [Ee][Xx][Ee][Cc]) al_norm=EXEC ;;
    [Ss][Ii][Nn][Gg][Ll][Ee]) al_norm=SINGLE ;;
    [Hh][Aa][Ll][Tt]) al_norm=HALT ;;
    *) al_norm=INVALID ;;
  esac
}

al_norm_storage() {
  case "$1" in
    [Pp][Ee][Rr][Ss][Ii][Ss][Tt][Ee][Nn][Tt]) al_norm=PERSISTENT ;;
    [Vv][Oo][Ll][Aa][Tt][Ii][Ll][Ee]) al_norm=VOLATILE ;;
    [Aa][Uu][Tt][Oo]) al_norm=AUTO ;;
    [Nn][Oo][Nn][Ee]) al_norm=NONE ;;
    *) al_norm=INVALID ;;
  esac
}

al_parse_audit_conf() {
  set -f
  while IFS= read -r al_line || [ -n "$al_line" ]; do
    set -- $al_line
    [ $# -ge 1 ] || continue
    case "$1" in '#'*) continue ;; esac
    al_k=""
    al_v=""
    for al_tok in "$@"; do
      case "$al_tok" in '#'*) break ;; esac
      case "$al_tok" in '=') continue ;; esac
      if [ -z "$al_k" ]; then
        case "$al_tok" in
          *=*) al_k=${al_tok%%=*}; al_v=${al_tok#*=} ;;
          *) al_k=$al_tok ;;
        esac
      elif [ -z "$al_v" ]; then
        al_v=$al_tok
        break
      fi
    done
    case "$al_k" in
      max_log_file_action)
        al_norm_action "$al_v"
        al_audit_max=$al_norm
        ;;
      space_left_action)
        al_norm_action "$al_v"
        al_audit_space=$al_norm
        ;;
    esac
  done < "$1"
  set +f
}

al_parse_journal_file() {
  set -f
  al_section=""
  while IFS= read -r al_line || [ -n "$al_line" ]; do
    set -- $al_line
    [ $# -ge 1 ] || continue
    case "$1" in
      '#'*) continue ;;
      \[*\]) al_section=$1; continue ;;
    esac
    al_k=""
    al_v=""
    for al_tok in "$@"; do
      case "$al_tok" in '#'*) break ;; esac
      case "$al_tok" in '=') continue ;; esac
      if [ -z "$al_k" ]; then
        case "$al_tok" in
          *=*) al_k=${al_tok%%=*}; al_v=${al_tok#*=} ;;
          *) al_k=$al_tok ;;
        esac
      elif [ -z "$al_v" ]; then
        al_v=$al_tok
        break
      fi
    done
    if [ "$al_k" = "Storage" ] && { [ -z "$al_section" ] || [ "$al_section" = "[Journal]" ]; }; then
      al_norm_storage "$al_v"
      al_journal_storage=$al_norm
    fi
  done < "$1"
  set +f
}

al_audit_state=ABSENT
al_audit_max=UNSET
al_audit_space=UNSET
if [ -e /etc/audit/auditd.conf ]; then
  if [ -r /etc/audit/auditd.conf ]; then
    al_audit_state=OK
    al_parse_audit_conf /etc/audit/auditd.conf
  else
    al_audit_state=UNREADABLE
  fi
fi

al_rules_state=ABSENT
al_rules_seen=0
al_rules_nonempty=0
al_rules_unreadable=0
if [ -e /etc/audit/audit.rules ]; then
  al_rules_seen=1
  if [ -r /etc/audit/audit.rules ]; then
    if [ -s /etc/audit/audit.rules ]; then al_rules_nonempty=1; fi
  else
    al_rules_unreadable=1
  fi
fi
if [ -d /etc/audit/rules.d ]; then
  al_rules_seen=1
  if [ -r /etc/audit/rules.d ] && [ -x /etc/audit/rules.d ]; then
    for al_f in /etc/audit/rules.d/*.rules; do
      if [ -e "$al_f" ]; then
        if [ -r "$al_f" ]; then
          if [ -s "$al_f" ]; then al_rules_nonempty=1; fi
        else
          al_rules_unreadable=1
        fi
      fi
    done
  else
    al_rules_unreadable=1
  fi
fi
if [ "$al_rules_nonempty" -eq 1 ]; then
  al_rules_state=NONEMPTY
elif [ "$al_rules_unreadable" -gt 0 ]; then
  al_rules_state=UNREADABLE
elif [ "$al_rules_seen" -eq 1 ]; then
  al_rules_state=EMPTY
else
  al_rules_state=ABSENT
fi

al_journal_state=ABSENT
al_journal_storage=UNSET
al_jreadable=0
al_junreadable=0
if [ -e /etc/systemd/journald.conf ]; then
  if [ -r /etc/systemd/journald.conf ]; then
    al_jreadable=1
    al_parse_journal_file /etc/systemd/journald.conf
  else
    al_junreadable=1
  fi
fi
if [ -d /etc/systemd/journald.conf.d ]; then
  if [ -r /etc/systemd/journald.conf.d ] && [ -x /etc/systemd/journald.conf.d ]; then
    for al_f in /etc/systemd/journald.conf.d/*.conf; do
      if [ -e "$al_f" ]; then
        if [ -r "$al_f" ]; then
          al_jreadable=1
          al_parse_journal_file "$al_f"
        else
          al_junreadable=1
        fi
      fi
    done
  else
    al_junreadable=1
  fi
fi
if [ "$al_junreadable" -gt 0 ]; then
  al_journal_state=UNREADABLE
elif [ "$al_jreadable" -gt 0 ]; then
  al_journal_state=OK
else
  al_journal_state=ABSENT
fi

al_journal_dir=UNKNOWN
if [ -d /var/log/journal ]; then
  al_journal_dir=PRESENT
elif [ -r /var/log ] && [ -x /var/log ]; then
  al_journal_dir=ABSENT
else
  al_journal_dir=UNKNOWN
fi

al_logrotate_conf=ABSENT
if [ -e /etc/logrotate.conf ]; then
  if [ -r /etc/logrotate.conf ]; then
    al_logrotate_conf=OK
  else
    al_logrotate_conf=UNREADABLE
  fi
fi
al_logrotate_d=ABSENT
al_logrotate_d_files=0
if [ -d /etc/logrotate.d ]; then
  if [ -r /etc/logrotate.d ] && [ -x /etc/logrotate.d ]; then
    al_logrotate_d=OK
    for al_f in /etc/logrotate.d/*; do
      if [ -f "$al_f" ]; then
        al_logrotate_d_files=$((al_logrotate_d_files+1))
      fi
    done
  else
    al_logrotate_d=UNREADABLE
  fi
fi

printf 'AL_AUDIT_CONF_STATE=%s\n' "$al_audit_state"
printf 'AL_AUDIT_MAX_LOG_FILE_ACTION=%s\n' "$al_audit_max"
printf 'AL_AUDIT_SPACE_LEFT_ACTION=%s\n' "$al_audit_space"
printf 'AL_AUDIT_RULES_STATE=%s\n' "$al_rules_state"
printf 'AL_JOURNAL_CONF_STATE=%s\n' "$al_journal_state"
printf 'AL_JOURNAL_STORAGE=%s\n' "$al_journal_storage"
printf 'AL_JOURNAL_DIR=%s\n' "$al_journal_dir"
printf 'AL_LOGROTATE_CONF_STATE=%s\n' "$al_logrotate_conf"
printf 'AL_LOGROTATE_D_STATE=%s\n' "$al_logrotate_d"
printf 'AL_LOGROTATE_D_FILES=%s\n' "$al_logrotate_d_files"
printf 'AL_DONE=1\n'
`

// standardSecurityScript 返回单项标准安全检查的固定只读 POSIX sh 片段。
// 片段不包含外层 sh -c 包装或审计分段标记，未知 ID 返回空串。
func standardSecurityScript(id string) string {
	switch id {
	case stdCheckFilePermissions:
		return standardSecurityScriptHeader + stdFilePermissionsScript
	case stdCheckAccountPolicy:
		return standardSecurityScriptHeader + stdAccountPolicyScript
	case stdCheckMandatoryAccess:
		return standardSecurityScriptHeader + stdMandatoryAccessScript
	case stdCheckAuditLogging:
		return standardSecurityScriptHeader + stdAuditLoggingScript
	}
	return ""
}

func standardSecurityBaseFinding(id string) Finding {
	base := Finding{
		ID:       id,
		Category: CategorySystem,
		TitleKey: "security.finding." + id,
	}
	switch id {
	case stdCheckFilePermissions:
		base.Category = CategorySystem
		base.Title = "系统配置与密钥目录权限"
	case stdCheckAccountPolicy:
		base.Category = CategoryAccess
		base.Title = "账号锁定、有效期与交互登录策略"
	case stdCheckMandatoryAccess:
		base.Category = CategoryAccess
		base.Title = "强制访问控制（SELinux/AppArmor）"
	case stdCheckAuditLogging:
		base.Category = CategorySystem
		base.Title = "审计、日志持久化与轮转配置"
	}
	return base
}

func safeStandardToken(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' || c == ':' {
			continue
		}
		return false
	}
	return true
}

func parseStandardOutput(output string) map[string]string {
	consistent := true
	fields := make(map[string]string)
	normalized := strings.ReplaceAll(output, "\r\n", "\n")
	for _, rawLine := range strings.Split(normalized, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if !safeStandardToken(key) || !safeStandardToken(val) {
			continue
		}
		// These collectors emit exactly one value per key. A later line
		// must never turn conflicting evidence into a pass.
		if _, duplicate := fields[key]; duplicate {
			consistent = false
			fields[key] = "INVALID"
			continue
		}
		fields[key] = val
	}
	if !consistent {
		delete(fields, "AP_DONE")
		delete(fields, "MA_DONE")
		delete(fields, "AL_DONE")
	}
	return fields
}

func stdFieldInt(fields map[string]string, key string, max int) (int, bool) {
	raw, ok := fields[key]
	if !ok || raw == "" {
		return 0, false
	}
	if len(raw) > 9 {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > max {
		return 0, false
	}
	return n, true
}

func stdFieldSignedInt(raw string, maxAbs int) (int, bool) {
	if raw == "" || len(raw) > 10 {
		return 0, false
	}
	neg := false
	s := raw
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	if s == "" || len(s) > 9 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n > maxAbs {
		return 0, false
	}
	if neg {
		return -n, true
	}
	return n, true
}

func stdMaxSeverity(current, candidate string) string {
	rank := func(sev string) int {
		switch sev {
		case SeverityHigh:
			return 5
		case SeverityMedium:
			return 4
		case SeverityLow:
			return 3
		case SeverityInfo:
			return 2
		case SeverityPass:
			return 1
		default:
			return 0
		}
	}
	if rank(candidate) > rank(current) {
		return candidate
	}
	return current
}

type stdRisk struct {
	severity string
	text     string
}

func stdRiskSummary(risks []stdRisk) (string, string) {
	severity := SeverityPass
	seen := make(map[string]bool)
	lines := make([]string, 0, len(risks))
	for _, r := range risks {
		severity = stdMaxSeverity(severity, r.severity)
		if !seen[r.text] {
			seen[r.text] = true
			lines = append(lines, r.text)
		}
	}
	return severity, strings.Join(lines, "；")
}

func stdCompleteFinding(base Finding, risks []stdRisk, incomplete []string, evidenceParts []string, passSummary, passRecommendation, riskSummary, riskRecommendation, incompleteSummary, incompleteRecommendation string) Finding {
	severity, riskText := stdRiskSummary(risks)
	hasRisk := severity != SeverityPass
	hasIncomplete := len(incomplete) > 0

	parts := make([]string, 0, len(evidenceParts)+len(risks)+len(incomplete)+2)
	parts = append(parts, evidenceParts...)
	for _, r := range risks {
		parts = append(parts, "风险: "+r.text)
	}
	seen := make(map[string]bool)
	for _, reason := range incomplete {
		if reason == "" || seen[reason] {
			continue
		}
		seen[reason] = true
		parts = append(parts, "未完成: "+reason)
	}
	base.Evidence = truncateEvidence(strings.Join(parts, "\n"), maxEvidenceRunes)

	switch {
	case hasIncomplete:
		base.Status = CheckIncomplete
		if hasRisk {
			base.Severity = severity
			base.Summary = incompleteSummary
			if riskText != "" {
				base.Summary = incompleteSummary + "已确认风险: " + riskText
			}
			base.Recommendation = riskRecommendation + " " + incompleteRecommendation
		} else {
			base.Severity = SeverityInfo
			base.Summary = incompleteSummary
			base.Recommendation = incompleteRecommendation
		}
	case hasRisk:
		base.Status = CheckChecked
		base.Severity = severity
		base.Summary = riskSummary
		if riskText != "" {
			base.Summary = riskSummary + " " + riskText
		}
		base.Recommendation = riskRecommendation
	default:
		base.Status = CheckChecked
		base.Severity = SeverityPass
		base.Summary = passSummary
		base.Recommendation = passRecommendation
	}
	return base
}

func standardSecurityFinding(id, output string) Finding {
	switch id {
	case stdCheckFilePermissions:
		return evaluateStandardFilePermissions(output)
	case stdCheckAccountPolicy:
		return evaluateStandardAccountPolicy(output)
	case stdCheckMandatoryAccess:
		return evaluateStandardMandatoryAccess(output)
	case stdCheckAuditLogging:
		return evaluateStandardAuditLogging(output)
	}
	return Finding{
		ID:             id,
		Category:       CategorySystem,
		Title:          "未知标准体检项",
		TitleKey:       "security.finding.unknown",
		Status:         CheckIncomplete,
		Severity:       SeverityInfo,
		Summary:        "未知的标准体检检查项，无法执行检查。",
		Evidence:       "未提供可执行的标准检查脚本。",
		Recommendation: "核对标准体检检查项 ID 后重新运行；本次不判定为通过。",
	}
}

type stdFPMeta struct {
	kind    string
	label   string
	state   string
	uid     string
	gid     string
	mode    string
	uidOK   bool
	gidOK   bool
	modeVal uint64
	modeOK  bool
}

func parseStandardFPItems(output string) (map[string]*stdFPMeta, []*stdFPMeta, map[string]string, bool) {
	items := make(map[string]*stdFPMeta)
	scans := make([]*stdFPMeta, 0)
	flags := make(map[string]string)
	consistent := true
	var current *stdFPMeta
	normalized := strings.ReplaceAll(output, "\r\n", "\n")
	for _, rawLine := range strings.Split(normalized, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if !safeStandardToken(key) || !safeStandardToken(val) {
			continue
		}
		switch key {
		case "FP_DONE", "FP_SCAN_SUDOERS_DIR", "FP_SCAN_CRON_DIR", "FP_SCAN_SSH_KEYS_DIR":
			if _, duplicate := flags[key]; duplicate {
				consistent = false
			}
			flags[key] = val
		case "FP_ITEM":
			current = &stdFPMeta{kind: "fixed", label: val}
			if _, duplicate := items[val]; duplicate {
				consistent = false
			}
			items[val] = current
		case "FP_SCAN_ITEM":
			current = &stdFPMeta{kind: "scan", label: val}
			scans = append(scans, current)
		case "FP_STATE":
			if current != nil && current.kind == "fixed" {
				current.state = val
			}
		case "FP_SCAN_STATE":
			if current != nil && current.kind == "scan" {
				current.state = val
			}
		case "FP_UID":
			if current != nil && current.kind == "fixed" {
				current.uid = val
			}
		case "FP_SCAN_UID":
			if current != nil && current.kind == "scan" {
				current.uid = val
			}
		case "FP_GID":
			if current != nil && current.kind == "fixed" {
				current.gid = val
			}
		case "FP_SCAN_GID":
			if current != nil && current.kind == "scan" {
				current.gid = val
			}
		case "FP_MODE":
			if current != nil && current.kind == "fixed" {
				current.mode = val
			}
		case "FP_SCAN_MODE":
			if current != nil && current.kind == "scan" {
				current.mode = val
			}
		}
	}
	for _, item := range items {
		validateStandardFPMeta(item)
	}
	for _, item := range scans {
		validateStandardFPMeta(item)
	}
	return items, scans, flags, consistent && flags["FP_DONE"] == "1"
}

func validateStandardFPMeta(item *stdFPMeta) {
	if item == nil {
		return
	}
	u, uerr := strconv.Atoi(item.uid)
	g, gerr := strconv.Atoi(item.gid)
	m, merr := strconv.ParseUint(item.mode, 8, 16)
	if uerr == nil && u >= 0 && u <= 2147483647 {
		item.uidOK = true
	}
	if gerr == nil && g >= 0 && g <= 2147483647 {
		item.gidOK = true
	}
	if merr == nil && m <= 07777 {
		item.modeVal = m
		item.modeOK = true
	}
}

var stdFPFixedOrder = []struct {
	key  string
	path string
}{
	{"passwd", "/etc/passwd"},
	{"group", "/etc/group"},
	{"shadow", "/etc/shadow"},
	{"gshadow", "/etc/gshadow"},
	{"sudoers", "/etc/sudoers"},
	{"sshd_config", "/etc/ssh/sshd_config"},
	{"crontab", "/etc/crontab"},
	{"sudoers_dir", "/etc/sudoers.d"},
	{"ssh_dir", "/etc/ssh"},
	{"root_ssh_dir", "/root/.ssh"},
	{"root_authorized_keys", "/root/.ssh/authorized_keys"},
	{"ssl_private", "/etc/ssl/private"},
	{"cron_d", "/etc/cron.d"},
}

var stdFPRequired = map[string]bool{
	"passwd": true,
	"group":  true,
	"shadow": true,
}

func evaluateStandardFilePermissions(output string) Finding {
	base := standardSecurityBaseFinding(stdCheckFilePermissions)
	items, scans, flags, done := parseStandardFPItems(output)
	var risks []stdRisk
	var incomplete []string
	var evidence []string

	if !done {
		incomplete = append(incomplete, "采集输出不完整或缺少完成标记")
	}

	addRisk := func(severity, text string) {
		risks = append(risks, stdRisk{severity: severity, text: text})
	}
	addIncomplete := func(text string) {
		incomplete = append(incomplete, text)
	}
	metaValid := func(label string, item *stdFPMeta) bool {
		if item == nil {
			return false
		}
		if item.state != "OK" {
			return false
		}
		if !item.uidOK || !item.gidOK || !item.modeOK {
			addIncomplete(fmt.Sprintf("%s 元数据格式无法识别", label))
			return false
		}
		return true
	}

	for _, entry := range stdFPFixedOrder {
		item := items[entry.key]
		if item == nil {
			if stdFPRequired[entry.key] {
				addIncomplete(fmt.Sprintf("%s 元数据缺失", entry.path))
			} else if done {
				addIncomplete(fmt.Sprintf("%s 元数据段缺失", entry.path))
			}
			continue
		}
		switch item.state {
		case "ABSENT":
			if stdFPRequired[entry.key] {
				addIncomplete(fmt.Sprintf("%s 不存在或无法读取", entry.path))
			}
			continue
		case "UNREADABLE":
			addIncomplete(fmt.Sprintf("%s 元数据不可读（权限不足或状态未知）", entry.path))
			continue
		case "OK":
		default:
			addIncomplete(fmt.Sprintf("%s 状态无法识别", entry.path))
			continue
		}
		if !metaValid(entry.path, item) {
			continue
		}
		if item.uid != "0" {
			addRisk(SeverityHigh, fmt.Sprintf("%s 属主不是 root", entry.path))
		}
		mode := item.modeVal
		switch entry.key {
		case "passwd", "group":
			if mode&0002 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 允许其他用户写入", entry.path))
			} else if mode&0020 != 0 {
				addRisk(SeverityMedium, fmt.Sprintf("%s 允许同组用户写入", entry.path))
			}
		case "shadow", "gshadow":
			if mode&0007 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 对其他用户开放访问", entry.path))
			}
			if mode&0020 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 允许同组用户写入", entry.path))
			}
		case "sudoers":
			if mode&0002 != 0 || mode&0020 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 允许其他用户或同组用户写入", entry.path))
			}
			if mode&0004 != 0 || mode&0001 != 0 {
				addRisk(SeverityMedium, fmt.Sprintf("%s 对其他用户可读或可执行", entry.path))
			}
			if item.gid != "0" {
				addRisk(SeverityMedium, fmt.Sprintf("%s 所属组不是 root 组", entry.path))
			}
		case "sshd_config", "crontab":
			if mode&0002 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 允许其他用户写入", entry.path))
			}
			if mode&0020 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 允许同组用户写入", entry.path))
			}
		case "sudoers_dir", "cron_d", "ssh_dir":
			if mode&0002 != 0 || mode&0020 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 允许其他用户或同组用户写入", entry.path))
			}
		case "ssl_private":
			if mode&0002 != 0 || mode&0020 != 0 || mode&0007 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 权限过宽，私钥目录可被非授权用户访问或修改", entry.path))
			}
		case "root_ssh_dir":
			if mode&0002 != 0 || mode&0020 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 允许其他用户或同组用户写入", entry.path))
			} else if mode&0077 != 0 {
				addRisk(SeverityMedium, fmt.Sprintf("%s 对其他用户或同组用户暴露访问权限", entry.path))
			}
		case "root_authorized_keys":
			if mode&0002 != 0 || mode&0020 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 允许其他用户或同组用户写入", entry.path))
			}
		}
		evidence = append(evidence, fmt.Sprintf("%s 元数据: 属主 UID=%s, GID=%s, 权限 %04o", entry.path, item.uid, item.gid, item.modeVal))
	}

	scanMarker := func(marker, label string, dirPresent bool) {
		state := flags[marker]
		switch state {
		case "OK":
			if !dirPresent {
				addIncomplete(fmt.Sprintf("%s 扫描标记与目录状态不一致", label))
			}
		case "UNREADABLE":
			addIncomplete(fmt.Sprintf("%s 无法枚举（权限不足）", label))
		case "":
			if dirPresent && done {
				addIncomplete(fmt.Sprintf("%s 扫描结果缺失", label))
			}
		default:
			addIncomplete(fmt.Sprintf("%s 扫描状态无法识别", label))
		}
	}
	dirOK := func(label string) bool {
		item := items[label]
		if item == nil {
			return false
		}
		if item.state == "ABSENT" {
			return false
		}
		if item.state == "OK" && item.uidOK && item.gidOK && item.modeOK {
			return true
		}
		return false
	}
	scanMarker("FP_SCAN_SUDOERS_DIR", "/etc/sudoers.d 内配置文件", dirOK("sudoers_dir"))
	scanMarker("FP_SCAN_CRON_DIR", "/etc/cron.d 内配置文件", dirOK("cron_d"))
	scanMarker("FP_SCAN_SSH_KEYS_DIR", "/etc/ssh 主机私钥文件", dirOK("ssh_dir"))

	scanCounts := make(map[string]int)
	for _, item := range scans {
		label := "扫描文件"
		switch item.label {
		case "sudoers_file":
			label = "/etc/sudoers.d 内配置文件"
		case "cron_file":
			label = "/etc/cron.d 内配置文件"
		case "ssh_host_key":
			label = "/etc/ssh 主机私钥文件"
		default:
			addIncomplete("发现未知的扫描条目类型")
			continue
		}
		scanCounts[item.label]++
		if item.state != "OK" {
			if item.state == "UNREADABLE" {
				addIncomplete(fmt.Sprintf("%s 元数据不可读", label))
			} else {
				addIncomplete(fmt.Sprintf("%s 状态无法识别", label))
			}
			continue
		}
		if !item.uidOK || !item.gidOK || !item.modeOK {
			addIncomplete(fmt.Sprintf("%s 元数据格式无法识别", label))
			continue
		}
		if item.uid != "0" {
			addRisk(SeverityHigh, fmt.Sprintf("%s 属主不是 root", label))
		}
		mode := item.modeVal
		switch item.label {
		case "sudoers_file":
			if mode&0002 != 0 || mode&0020 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 允许其他用户或同组用户写入", label))
			}
			if mode&0004 != 0 {
				addRisk(SeverityMedium, fmt.Sprintf("%s 对其他用户可读", label))
			}
		case "cron_file":
			if mode&0002 != 0 || mode&0020 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 允许其他用户或同组用户写入", label))
			}
		case "ssh_host_key":
			if mode&0077 != 0 {
				addRisk(SeverityHigh, fmt.Sprintf("%s 权限过宽，私钥可被同组或其他用户访问", label))
			}
		}
	}
	for _, label := range []string{"sudoers_file", "cron_file", "ssh_host_key"} {
		if count := scanCounts[label]; count > 0 {
			switch label {
			case "sudoers_file":
				evidence = append(evidence, fmt.Sprintf("/etc/sudoers.d 内配置文件: 已检查 %d 个（仅元数据）", count))
			case "cron_file":
				evidence = append(evidence, fmt.Sprintf("/etc/cron.d 内配置文件: 已检查 %d 个（仅元数据）", count))
			case "ssh_host_key":
				evidence = append(evidence, fmt.Sprintf("/etc/ssh 主机私钥文件: 已检查 %d 个（仅元数据）", count))
			}
		}
	}
	if len(evidence) == 0 {
		evidence = append(evidence, "未获取到可用的文件元数据。")
	}
	return stdCompleteFinding(
		base, risks, incomplete, evidence,
		"已核对系统配置与密钥目录的属主和权限，未发现过宽权限。",
		"定期复核系统配置、密钥目录与 sudoers 的属主和权限变更。",
		"发现系统配置或密钥目录权限风险。",
		"按最小权限原则将相关配置与密钥目录属主设为 root，移除组或其他用户写权限，复核后重新体检。",
		"部分系统配置或密钥目录元数据缺失或不可读，无法完成全部权限核对。",
		"使用具备只读元数据权限的账号重新采集；未确认项不判定为通过。",
	)
}

func stdIntValue(fields map[string]string, key string, max int) (int, string) {
	raw, ok := fields[key]
	if !ok {
		return 0, "MISSING"
	}
	if raw == "UNSET" {
		return 0, "UNSET"
	}
	if raw == "INVALID" {
		return 0, "INVALID"
	}
	n, valid := stdFieldSignedInt(raw, max)
	if !valid || n < 0 {
		return 0, "INVALID"
	}
	return n, "OK"
}

func evaluateStandardAccountPolicy(output string) Finding {
	base := standardSecurityBaseFinding(stdCheckAccountPolicy)
	fields := parseStandardOutput(output)
	var risks []stdRisk
	var incomplete []string
	var evidence []string
	addRisk := func(severity, text string) {
		risks = append(risks, stdRisk{severity: severity, text: text})
	}
	addIncomplete := func(text string) {
		incomplete = append(incomplete, text)
	}
	if fields["AP_DONE"] != "1" {
		addIncomplete("采集输出不完整或缺少完成标记")
	}

	loginState := fields["AP_LOGIN_DEFS_STATE"]
	switch loginState {
	case "OK":
		evidence = append(evidence, "/etc/login.defs 可读")
	case "ABSENT", "UNREADABLE":
		addIncomplete("/etc/login.defs 缺失或不可读，无法确认密码有效期策略")
	default:
		addIncomplete("/etc/login.defs 状态无法识别")
	}
	if loginState == "OK" {
		if n, state := stdIntValue(fields, "AP_PASS_MAX_DAYS", 1000000); state == "OK" {
			evidence = append(evidence, fmt.Sprintf("密码最长有效期: %d 天", n))
			if n == 0 || n > 365 {
				addRisk(SeverityMedium, fmt.Sprintf("密码最长有效期配置为 %d 天（或永不过期）", n))
			}
		} else if state == "UNSET" {
			evidence = append(evidence, "密码最长有效期: 未配置")
			addRisk(SeverityMedium, "未配置密码最长有效期，账号密码可能不会过期")
		} else if state == "INVALID" {
			addIncomplete("PASS_MAX_DAYS 配置值无法识别")
		}
		if n, state := stdIntValue(fields, "AP_PASS_MIN_DAYS", 1000000); state == "OK" {
			evidence = append(evidence, fmt.Sprintf("密码最短使用间隔: %d 天", n))
			if n < 1 {
				addRisk(SeverityLow, "未限制密码最短使用间隔（PASS_MIN_DAYS 小于 1）")
			}
		} else if state == "UNSET" {
			evidence = append(evidence, "密码最短使用间隔: 未配置")
			addRisk(SeverityLow, "未配置密码最短使用间隔")
		} else if state == "INVALID" {
			addIncomplete("PASS_MIN_DAYS 配置值无法识别")
		}
		if n, state := stdIntValue(fields, "AP_PASS_WARN_AGE", 1000000); state == "OK" {
			evidence = append(evidence, fmt.Sprintf("密码过期提前提醒: %d 天", n))
			if n < 7 {
				addRisk(SeverityLow, fmt.Sprintf("密码过期提前提醒仅 %d 天（建议不少于 7 天）", n))
			}
		} else if state == "UNSET" {
			evidence = append(evidence, "密码过期提前提醒: 未配置")
			addRisk(SeverityLow, "未配置密码过期提前提醒天数")
		} else if state == "INVALID" {
			addIncomplete("PASS_WARN_AGE 配置值无法识别")
		}
	}

	useraddState := fields["AP_USERADD_STATE"]
	switch useraddState {
	case "OK":
		evidence = append(evidence, "/etc/default/useradd 可读")
		if raw, ok := fields["AP_USERADD_INACTIVE"]; ok {
			if raw == "UNSET" {
				evidence = append(evidence, "默认账号不活跃锁定: 未配置")
				addRisk(SeverityMedium, "未配置默认账号不活跃锁定天数（INACTIVE）")
			} else if raw == "INVALID" {
				addIncomplete("useradd 默认 INACTIVE 配置值无法识别")
			} else if n, valid := stdFieldSignedInt(raw, 1000000); valid {
				evidence = append(evidence, fmt.Sprintf("默认账号不活跃锁定: %d 天", n))
				if n <= 0 {
					addRisk(SeverityMedium, "默认账号不活跃锁定未启用（INACTIVE 小于等于 0）")
				} else if n > 365 {
					addRisk(SeverityMedium, fmt.Sprintf("默认账号不活跃锁定天数过宽（%d 天）", n))
				}
			} else {
				addIncomplete("useradd 默认 INACTIVE 配置值无法识别")
			}
		} else {
			addIncomplete("缺少 useradd 默认 INACTIVE 状态")
		}
	case "ABSENT", "UNREADABLE":
		addIncomplete("/etc/default/useradd 缺失或不可读，无法确认默认账号不活跃锁定策略")
	default:
		addIncomplete("/etc/default/useradd 状态无法识别")
	}

	pamState := fields["AP_PAM_STATE"]
	switch pamState {
	case "OK":
		evidence = append(evidence, "PAM 认证配置可读")
		lock := fields["AP_PAM_LOCK"]
		confState := fields["AP_FAILLOCK_CONF_STATE"]
		if confState == "UNREADABLE" && lock != "yes" {
			addIncomplete("/etc/security/faillock.conf 不可读，无法确认登录失败锁定策略")
		}
		switch lock {
		case "yes":
			evidence = append(evidence, "登录失败锁定: PAM 已配置")
			switch confState {
			case "OK", "ABSENT":
				if confState == "OK" {
					evidence = append(evidence, "/etc/security/faillock.conf 可读")
				}
			case "UNREADABLE":
				addIncomplete("/etc/security/faillock.conf 不可读，无法确认登录失败锁定阈值")
			default:
				addIncomplete("faillock 配置状态无法识别")
			}
			confDenyRaw := fields["AP_FAILLOCK_CONF_DENY"]
			pamDenyRaw := fields["AP_PAM_DENY"]
			deny, denyState := 0, "UNSET"
			if confState == "OK" || confState == "ABSENT" {
				if confDenyRaw == "INVALID" || pamDenyRaw == "INVALID" {
					denyState = "INVALID"
				} else if confDenyRaw != "" && confDenyRaw != "UNSET" {
					if n, ok := stdFieldSignedInt(confDenyRaw, 1000000); ok {
						deny, denyState = n, "OK"
					} else {
						denyState = "INVALID"
					}
				} else if pamDenyRaw != "" && pamDenyRaw != "UNSET" {
					if n, ok := stdFieldSignedInt(pamDenyRaw, 1000000); ok {
						deny, denyState = n, "OK"
					} else {
						denyState = "INVALID"
					}
				}
			}
			switch denyState {
			case "OK":
				evidence = append(evidence, fmt.Sprintf("登录失败锁定阈值: %d 次", deny))
				if deny <= 0 {
					addRisk(SeverityMedium, "登录失败锁定阈值未生效（deny 小于等于 0）")
				} else if deny > 5 {
					addRisk(SeverityMedium, fmt.Sprintf("登录失败锁定阈值过宽（%d 次）", deny))
				}
			case "UNSET":
				addIncomplete("PAM 已启用失败锁定，但未确认登录失败阈值")
			case "INVALID":
				addIncomplete("登录失败锁定阈值配置值无法识别")
			}
			if fields["AP_PAM_UNLOCK_TIME"] == "INVALID" || fields["AP_FAILLOCK_CONF_UNLOCK"] == "INVALID" {
				addIncomplete("登录失败锁定时长配置值无法识别")
			}
		case "no":
			evidence = append(evidence, "登录失败锁定: PAM 未配置")
			addRisk(SeverityMedium, "PAM 未启用登录失败账号锁定（pam_faillock/pam_tally2）")
		default:
			addIncomplete("PAM 登录失败锁定状态无法识别")
		}
	case "ABSENT", "UNREADABLE":
		addIncomplete("PAM 配置缺失或不可读，无法确认登录失败锁定策略")
	default:
		addIncomplete("PAM 配置状态无法识别")
	}

	tmoutState := fields["AP_TMOUT_STATE"]
	switch tmoutState {
	case "OK":
		raw := fields["AP_TMOUT"]
		switch raw {
		case "UNSET":
			evidence = append(evidence, "交互登录空闲超时: 未配置")
			addRisk(SeverityMedium, "未配置交互登录空闲超时（TMOUT）")
		case "INVALID":
			addIncomplete("交互登录空闲超时配置值无法识别")
		default:
			if n, ok := stdFieldSignedInt(raw, 100000000); ok {
				evidence = append(evidence, fmt.Sprintf("交互登录空闲超时: %d 秒", n))
				if n <= 0 {
					addRisk(SeverityMedium, "交互登录空闲超时未生效（TMOUT 小于等于 0）")
				} else if n > 900 {
					addRisk(SeverityLow, fmt.Sprintf("交互登录空闲超时过宽（%d 秒，建议不超过 900 秒）", n))
				}
			} else {
				addIncomplete("交互登录空闲超时配置值无法识别")
			}
		}
	case "ABSENT", "UNREADABLE":
		addIncomplete("登录策略文件缺失或不可读，无法确认交互登录空闲超时")
	default:
		addIncomplete("交互登录空闲超时状态无法识别")
	}

	if len(evidence) == 0 {
		evidence = append(evidence, "未获取到可用的账号策略配置。")
	}
	return stdCompleteFinding(
		base, risks, incomplete, evidence,
		"账号有效期、登录失败锁定与交互登录空闲超时策略符合基线要求。",
		"定期复核账号有效期、PAM 失败锁定与登录空闲超时配置。",
		"发现账号政策或交互登录策略配置风险。",
		"按最小权限与最小暴露原则收紧密码有效期、失败锁定阈值和交互登录空闲超时，复核后重新体检。",
		"部分账号策略配置缺失或不可读，无法完成全部账号策略核对。",
		"使用具备只读权限的账号重新采集；未确认项不判定为通过，且不要采集口令或哈希。",
	)
}

func evaluateStandardMandatoryAccess(output string) Finding {
	base := standardSecurityBaseFinding(stdCheckMandatoryAccess)
	fields := parseStandardOutput(output)
	var risks []stdRisk
	var incomplete []string
	if fields["MA_DONE"] != "1" {
		incomplete = append(incomplete, "采集输出不完整或缺少完成标记")
	}
	sel := fields["MA_SELINUX_STATE"]
	aa := fields["MA_APPARMOR_STATE"]
	if sel == "" {
		incomplete = append(incomplete, "缺少 SELinux 状态")
	}
	if aa == "" {
		incomplete = append(incomplete, "缺少 AppArmor 状态")
	}
	selLabel := func(s string) string {
		switch s {
		case "ENFORCING":
			return "强制模式"
		case "PERMISSIVE":
			return "宽容模式"
		case "DISABLED":
			return "已禁用或未生效"
		case "NOT_INSTALLED":
			return "未安装或未启用"
		case "UNKNOWN":
			return "无法确认"
		default:
			return "状态无法识别"
		}
	}
	aaLabel := func(s string) string {
		switch s {
		case "ENFORCING":
			return "强制模式"
		case "ENFORCING_COMPLAIN":
			return "强制模式（部分 profile 为投诉模式）"
		case "COMPLAIN":
			return "投诉模式"
		case "ENABLED_NO_PROFILES":
			return "已启用但未加载 profile"
		case "ENABLED_UNCONFIRMED":
			return "已启用但无法确认运行模式"
		case "DISABLED":
			return "已禁用或未生效"
		case "NOT_INSTALLED":
			return "未安装或未启用"
		case "UNKNOWN":
			return "无法确认"
		default:
			return "状态无法识别"
		}
	}
	selKnown := sel == "ENFORCING" || sel == "PERMISSIVE" || sel == "DISABLED" || sel == "NOT_INSTALLED"
	aaKnown := aa == "ENFORCING" || aa == "ENFORCING_COMPLAIN" || aa == "COMPLAIN" || aa == "DISABLED" || aa == "NOT_INSTALLED"
	if sel != "" && !selKnown {
		incomplete = append(incomplete, "SELinux 状态无法确认")
	}
	if aa != "" && !aaKnown {
		incomplete = append(incomplete, "AppArmor 状态无法确认")
	}
	if aa == "ENABLED_NO_PROFILES" {
		incomplete = append(incomplete, "AppArmor 已启用但无法确认已加载 profile")
	}
	evidence := []string{
		"SELinux: " + selLabel(sel),
		"AppArmor: " + aaLabel(aa),
	}
	active := sel == "ENFORCING" || aa == "ENFORCING" || aa == "ENFORCING_COMPLAIN"
	if active {
		return stdCompleteFinding(
			base, risks, incomplete, evidence,
			"至少一项强制访问控制处于强制模式并生效，未将未安装的等效防护误判为风险。",
			"保持 SELinux 或 AppArmor 强制模式，定期复核策略加载与运行模式。",
			"",
			"",
			"部分强制访问控制状态无法确认，未能完成全部适用性核对。",
			"确认系统只读状态与安全文件系统挂载后重新采集；未确认项不判定为通过。",
		)
	}
	selGap := sel == "PERMISSIVE" || sel == "DISABLED"
	aaGap := aa == "COMPLAIN" || aa == "DISABLED" || aa == "ENABLED_NO_PROFILES"
	bothNotInstalled := sel == "NOT_INSTALLED" && aa == "NOT_INSTALLED"
	if selGap || aaGap || bothNotInstalled {
		risks = append(risks, stdRisk{severity: SeverityMedium, text: "未检测到处于强制模式的 SELinux 或 AppArmor 防护"})
	}
	return stdCompleteFinding(
		base, risks, incomplete, evidence,
		"至少一项强制访问控制处于强制模式并生效。",
		"保持 SELinux 或 AppArmor 强制模式，定期复核策略加载与运行模式。",
		"强制访问控制未处于强制模式或未启用。",
		"在适用发行版上启用并切到 SELinux 或 AppArmor 的强制模式，复核策略加载后重新体检。",
		"强制访问控制状态无法确认，未能完成适用性与运行模式核对。",
		"确认可读取 SELinux 安全文件系统或 AppArmor 参数与 profile 列表后重新采集；未确认项不判定为通过。",
	)
}

func evaluateStandardAuditLogging(output string) Finding {
	base := standardSecurityBaseFinding(stdCheckAuditLogging)
	fields := parseStandardOutput(output)
	var risks []stdRisk
	var incomplete []string
	var evidence []string
	addRisk := func(severity, text string) {
		risks = append(risks, stdRisk{severity: severity, text: text})
	}
	addIncomplete := func(text string) {
		incomplete = append(incomplete, text)
	}
	if fields["AL_DONE"] != "1" {
		addIncomplete("采集输出不完整或缺少完成标记")
	}

	auditState := fields["AL_AUDIT_CONF_STATE"]
	maxAction := fields["AL_AUDIT_MAX_LOG_FILE_ACTION"]
	spaceAction := fields["AL_AUDIT_SPACE_LEFT_ACTION"]
	validAction := func(s string) bool {
		switch s {
		case "ROTATE", "KEEP_LOGS", "SYSLOG", "SUSPEND", "IGNORE", "EXEC", "SINGLE", "HALT":
			return true
		}
		return false
	}
	switch auditState {
	case "OK":
		evidence = append(evidence, "/etc/audit/auditd.conf 可读")
		if maxAction == "" {
			addIncomplete("缺少 auditd 日志轮转动作配置")
		} else if maxAction == "INVALID" || !validAction(maxAction) {
			addIncomplete("auditd max_log_file_action 配置值无法识别")
		} else {
			evidence = append(evidence, "auditd 日志轮转动作: "+maxAction)
			if maxAction == "IGNORE" {
				addRisk(SeverityMedium, "auditd 日志轮转动作配置为 IGNORE，可能放弃轮转审计日志")
			}
		}
		if spaceAction == "INVALID" || (spaceAction != "" && spaceAction != "UNSET" && !validAction(spaceAction)) {
			addIncomplete("auditd space_left_action 配置值无法识别")
		} else if spaceAction == "IGNORE" {
			addRisk(SeverityMedium, "auditd 空间不足处置动作配置为 IGNORE")
		} else if spaceAction != "" && spaceAction != "UNSET" {
			evidence = append(evidence, "auditd 空间不足动作: "+spaceAction)
		}
	case "ABSENT":
		addRisk(SeverityMedium, "未发现 /etc/audit/auditd.conf，审计日志可能未启用")
	case "UNREADABLE":
		addIncomplete("/etc/audit/auditd.conf 不可读，无法确认审计配置")
	default:
		addIncomplete("auditd 配置状态无法识别")
	}

	rulesState := fields["AL_AUDIT_RULES_STATE"]
	switch rulesState {
	case "NONEMPTY":
		evidence = append(evidence, "审计规则: 已配置")
	case "EMPTY", "ABSENT":
		evidence = append(evidence, "审计规则: 未发现有效规则")
		if auditState == "OK" {
			addRisk(SeverityMedium, "未发现有效的审计规则配置（/etc/audit/audit.rules 或 rules.d）")
		}
	case "UNREADABLE":
		addIncomplete("审计规则配置不可读，无法确认审计范围")
	default:
		addIncomplete("审计规则状态无法识别")
	}

	journalState := fields["AL_JOURNAL_CONF_STATE"]
	storage, storagePresent := fields["AL_JOURNAL_STORAGE"]
	journalDir, journalDirPresent := fields["AL_JOURNAL_DIR"]
	if !storagePresent {
		addIncomplete("缺少 journald 存储状态")
	}
	if !journalDirPresent {
		addIncomplete("缺少 journald 日志目录状态")
	}
	switch journalState {
	case "OK":
		evidence = append(evidence, "journald 配置可读")
	case "ABSENT":
	case "UNREADABLE":
		addIncomplete("journald 配置不可读，无法确认日志持久化策略")
	default:
		addIncomplete("journald 配置状态无法识别")
	}
	switch journalDir {
	case "PRESENT":
		evidence = append(evidence, "/var/log/journal 目录存在")
	case "ABSENT":
		evidence = append(evidence, "/var/log/journal 目录不存在")
	case "UNKNOWN":
		if storage != "PERSISTENT" && storage != "VOLATILE" && storage != "NONE" {
			addIncomplete("无法确认 /var/log/journal 目录状态")
		}
	default:
		if journalDir != "" {
			addIncomplete("journald 日志目录状态无法识别")
		}
	}
	if journalState == "OK" || journalState == "ABSENT" || journalState == "UNREADABLE" {
		switch storage {
		case "PERSISTENT":
			evidence = append(evidence, "journald 存储: persistent")
		case "VOLATILE", "NONE":
			evidence = append(evidence, "journald 存储: "+storage)
			addRisk(SeverityMedium, "journald 未配置持久化存储，重启后日志可能丢失")
		case "AUTO", "UNSET", "":
			if storage == "UNSET" || storage == "" {
				evidence = append(evidence, "journald 存储: 默认（auto）")
			} else {
				evidence = append(evidence, "journald 存储: auto")
			}
			switch journalDir {
			case "PRESENT":
			case "ABSENT":
				addRisk(SeverityMedium, "journald 默认存储未持久化（/var/log/journal 不存在）")
			case "UNKNOWN":
			default:
				addIncomplete("缺少 journald 日志目录状态")
			}
		case "INVALID":
			addIncomplete("journald Storage 配置值无法识别")
		default:
			addIncomplete("journald 存储状态无法识别")
		}
	}

	logrotateConf := fields["AL_LOGROTATE_CONF_STATE"]
	logrotateD := fields["AL_LOGROTATE_D_STATE"]
	dropinCount, dropinOK := stdFieldInt(fields, "AL_LOGROTATE_D_FILES", 1000000)
	switch logrotateConf {
	case "OK":
		evidence = append(evidence, "/etc/logrotate.conf 可读")
	case "ABSENT":
		if logrotateD == "OK" && dropinOK && dropinCount > 0 {
			addRisk(SeverityMedium, "缺少 /etc/logrotate.conf，日志轮转子配置可能未生效")
		} else {
			addRisk(SeverityMedium, "未发现有效的日志轮转配置")
		}
	case "UNREADABLE":
		addIncomplete("/etc/logrotate.conf 不可读，无法确认日志轮转配置")
	default:
		addIncomplete("/etc/logrotate.conf 状态无法识别")
	}
	switch logrotateD {
	case "OK":
		if !dropinOK {
			addIncomplete("日志轮转子配置数量无法识别")
		} else {
			evidence = append(evidence, fmt.Sprintf("/etc/logrotate.d 可读，子配置 %d 个", dropinCount))
		}
	case "ABSENT":
		evidence = append(evidence, "/etc/logrotate.d 目录不存在")
	case "UNREADABLE":
		addIncomplete("/etc/logrotate.d 不可读，无法确认日志轮转配置")
	default:
		addIncomplete("日志轮转子配置状态无法识别")
	}

	if len(evidence) == 0 {
		evidence = append(evidence, "未获取到可用的审计与日志配置。")
	}
	return stdCompleteFinding(
		base, risks, incomplete, evidence,
		"审计配置、日志持久化与轮转配置符合基线要求。",
		"定期复核 auditd 配置、journald 持久化目录与 logrotate 配置。",
		"发现审计、日志持久化或轮转配置风险。",
		"启用并持久化审计与系统日志，修正审计轮转动作并确保日志轮转配置生效后重新体检。",
		"部分审计或日志配置缺失或不可读，无法完成全部核对。",
		"使用具备只读配置读取权限的账号重新采集；未确认项不判定为通过，且不要读取日志正文。",
	)
}
