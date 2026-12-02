package securityaudit

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// BuildRemediationPlaybook 生成经过严格参数校验的防锁死可控加固剧本。
// 生成的剧本仅写入项目库供用户执行「差异预检 (--check --diff)」，绝不自动运行。
func BuildRemediationPlaybook(templateID string, hosts []RemediationHost) (string, string, error) {
	hostSelector := buildHostSelector(hosts)
	ports := collectUniqueSSHPorts(hosts)

	switch templateID {
	case TemplateHardenSSH:
		name := "安全加固 - SSH 防锁死加固"
		yamlText := fmt.Sprintf(`gather_facts: true
plays:
  - name: SSH 防锁死基线加固（先校验公钥再关闭密码登录）
    hosts: %q
    gather_facts: true
    tasks:
      - name: 校验当前运维用户存在有效 SSH 公钥（防锁死门禁）
        type: shell
        register: key_check
        changed_when: "false"
        ignore_errors: true
        args:
          command: "test -s \"$HOME/.ssh/authorized_keys\" && grep -qE '^[[:space:]]*(ssh-|ecdsa-|sk-)' \"$HOME/.ssh/authorized_keys\""

      - name: 断言 SSH 公钥存在，缺失时立即中止加固
        type: assert
        args:
          that:
            - "key_check.rc == 0"
          fail_msg: "未在 ~/.ssh/authorized_keys 检测到有效 SSH 公钥，已中止加固以防锁死"
          success_msg: "已确认存在可用 SSH 公钥，允许执行 SSH 加固"

      - name: 禁用 SSH 空密码登录
        type: lineinfile
        become: true
        args:
          path: /etc/ssh/sshd_config
          regexp: '^#?\s*PermitEmptyPasswords\b'
          line: 'PermitEmptyPasswords no'
          backup: true

      - name: 禁止 root 密码登录
        type: lineinfile
        become: true
        args:
          path: /etc/ssh/sshd_config
          regexp: '^#?\s*PermitRootLogin\b'
          line: 'PermitRootLogin prohibit-password'
          backup: true

      - name: 关闭 SSH 密码认证（仅保留密钥登录）
        type: lineinfile
        become: true
        args:
          path: /etc/ssh/sshd_config
          regexp: '^#?\s*PasswordAuthentication\b'
          line: 'PasswordAuthentication no'
          backup: true

      - name: 校验 sshd 配置语法无误
        type: shell
        become: true
        changed_when: "false"
        args:
          command: "sshd -t"

      - name: 重载 Debian/Ubuntu SSH 服务
        type: service
        become: true
        when: 'fleetkite_os_family == "Debian"'
        args:
          name: ssh
          state: reloaded

      - name: 重载 RedHat/Rocky SSH 服务
        type: service
        become: true
        when: 'fleetkite_os_family == "RedHat"'
        args:
          name: sshd
          state: reloaded
`, hostSelector)
		return name, yamlText, nil

	case TemplateEnableFirewall:
		name := "安全加固 - 防火墙安全启用"
		ufwAllowCmd := buildUFWAllowCommand(ports)
		firewalldAllowCmd := buildFirewalldAllowCommand(ports)
		yamlText := fmt.Sprintf(`gather_facts: true
plays:
  - name: 防火墙启用与 SSH 端口防锁死放行
    hosts: %q
    gather_facts: true
    tasks:
      - name: Debian/Ubuntu 先放行 SSH 端口再启用 UFW 防火墙
        type: shell
        become: true
        when: 'fleetkite_os_family == "Debian"'
        args:
          command: %q

      - name: RedHat/Rocky 启用并启动 firewalld 服务
        type: service
        become: true
        when: 'fleetkite_os_family == "RedHat"'
        args:
          name: firewalld
          state: started
          enabled: true

      - name: RedHat/Rocky 放行 SSH 端口并重载 firewalld
        type: shell
        become: true
        when: 'fleetkite_os_family == "RedHat"'
        args:
          command: %q
`, hostSelector, ufwAllowCmd, firewalldAllowCmd)
		return name, yamlText, nil

	case TemplateInstallFail2ban:
		name := "安全加固 - Fail2Ban 防爆破部署"
		yamlText := fmt.Sprintf(`gather_facts: true
plays:
  - name: 部署并启用 Fail2Ban SSH 防暴力破解防护
    hosts: %q
    gather_facts: true
    tasks:
      - name: Debian/Ubuntu 安装 fail2ban
        type: apt
        become: true
        when: 'fleetkite_os_family == "Debian"'
        args:
          name: fail2ban
          state: present
          update_cache: true

      - name: RedHat/Rocky 安装 fail2ban
        type: dnf
        become: true
        when: 'fleetkite_os_family == "RedHat"'
        args:
          name: fail2ban
          state: present

      - name: 确保 /etc/fail2ban/jail.d 目录存在
        type: file
        become: true
        args:
          path: /etc/fail2ban/jail.d
          state: directory
          mode: "0755"

      - name: 配置 fail2ban sshd 节标题
        type: lineinfile
        become: true
        args:
          path: /etc/fail2ban/jail.d/fleetkite-sshd.local
          regexp: '^\[sshd\]$'
          line: '[sshd]'
          create: true
          backup: true
          mode: "0644"

      - name: 启用 fail2ban sshd 防护规则
        type: lineinfile
        become: true
        args:
          path: /etc/fail2ban/jail.d/fleetkite-sshd.local
          regexp: '^enabled\s*='
          line: 'enabled = true'
          insertafter: '^\[sshd\]$'
          create: true
          mode: "0644"

      - name: 设置 fail2ban sshd 最大失败重试次数
        type: lineinfile
        become: true
        args:
          path: /etc/fail2ban/jail.d/fleetkite-sshd.local
          regexp: '^maxretry\s*='
          line: 'maxretry = 5'
          insertafter: '^enabled\s*='
          create: true
          mode: "0644"

      - name: 启用并启动 fail2ban 服务
        type: service
        become: true
        args:
          name: fail2ban
          state: started
          enabled: true
`, hostSelector)
		return name, yamlText, nil

	default:
		return "", "", fmt.Errorf("unsupported remediation template %q", templateID)
	}
}

func buildHostSelector(hosts []RemediationHost) string {
	if len(hosts) == 0 {
		return "all"
	}
	seen := make(map[string]bool, len(hosts))
	ips := make([]string, 0, len(hosts))
	for _, h := range hosts {
		ip := strings.TrimSpace(h.IP)
		if ip == "" || seen[ip] {
			continue
		}
		seen[ip] = true
		ips = append(ips, ip)
	}
	if len(ips) == 0 {
		return "all"
	}
	return strings.Join(ips, ",")
}

func collectUniqueSSHPorts(hosts []RemediationHost) []int {
	seen := make(map[int]bool)
	var ports []int
	for _, h := range hosts {
		p := h.Port
		if p <= 0 || p > 65535 {
			p = 22
		}
		if !seen[p] {
			seen[p] = true
			ports = append(ports, p)
		}
	}
	if len(ports) == 0 {
		return []int{22}
	}
	slices.Sort(ports)
	return ports
}

func buildUFWAllowCommand(ports []int) string {
	parts := make([]string, 0, len(ports)+1)
	for _, p := range ports {
		parts = append(parts, "ufw allow "+strconv.Itoa(p)+"/tcp")
	}
	parts = append(parts, "ufw --force enable")
	return strings.Join(parts, " && ")
}

func buildFirewalldAllowCommand(ports []int) string {
	parts := make([]string, 0, len(ports)+1)
	for _, p := range ports {
		parts = append(parts, "firewall-cmd --permanent --add-port="+strconv.Itoa(p)+"/tcp")
	}
	parts = append(parts, "firewall-cmd --reload")
	return strings.Join(parts, " && ")
}
