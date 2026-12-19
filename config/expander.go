package config

import (
	"fmt"
	"regexp"
	"strconv"
)

const (
	maxIPRangeDepth = 5    // 最大方括号区间层数
	maxIPRangeTotal = 1000 // 单条模式最多展开的主机数量
)

var bracketRangeRe = regexp.MustCompile(`\[(\d+)-(\d+)\]`)

// expandIPRange 处理目标地址中的 [start-end] 区间语法，支持多层递归展开。
// 遇到超限、逆序或数字溢出时返回错误，不做静默截断。
func expandIPRange(ip string) ([]string, error) {
	if err := validateBracketRanges(ip); err != nil {
		return nil, err
	}
	var totalCount int
	return expandIPRangeRecursive(ip, 0, &totalCount, maxIPRangeDepth, maxIPRangeTotal)
}

func validateBracketRanges(ip string) error {
	matches := bracketRangeRe.FindAllStringSubmatchIndex(ip, -1)
	if len(matches) == 0 {
		return nil
	}
	if len(matches) > maxIPRangeDepth {
		return fmt.Errorf("IP range %q exceeds maximum nesting depth of %d", ip, maxIPRangeDepth)
	}

	var product uint64 = 1
	for _, m := range matches {
		start, end, err := parseBracketBounds(ip, ip[m[2]:m[3]], ip[m[4]:m[5]])
		if err != nil {
			return err
		}
		diff := uint64(end) - uint64(start)
		if diff >= uint64(maxIPRangeTotal) {
			return fmt.Errorf("IP range %q exceeds maximum of %d hosts", ip, maxIPRangeTotal)
		}
		count := diff + 1
		if product > uint64(maxIPRangeTotal)/count {
			return fmt.Errorf("IP range %q exceeds maximum of %d hosts", ip, maxIPRangeTotal)
		}
		product *= count
	}
	return nil
}

func parseBracketBounds(ip, startStr, endStr string) (int, int, error) {
	start, err := strconv.Atoi(startStr)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid range start %q in %q: %w", startStr, ip, err)
	}
	end, err := strconv.Atoi(endStr)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid range end %q in %q: %w", endStr, ip, err)
	}
	if start > end {
		return 0, 0, fmt.Errorf("reversed IP range [%d-%d] in %q", start, end, ip)
	}
	return start, end, nil
}

func expandIPRangeRecursive(ip string, depth int, total *int, maxDepth, maxTotal int) ([]string, error) {
	loc := bracketRangeRe.FindStringSubmatchIndex(ip)
	if loc == nil {
		if *total >= maxTotal {
			return nil, fmt.Errorf("IP range expansion exceeds maximum of %d hosts", maxTotal)
		}
		*total++
		return []string{ip}, nil
	}

	// 仅在仍存在待展开区间时检查层数，同时拦截替换后动态拼接出的新区间。
	if depth >= maxDepth {
		return nil, fmt.Errorf("IP range %q exceeds maximum nesting depth of %d", ip, maxDepth)
	}

	start, end, err := parseBracketBounds(ip, ip[loc[2]:loc[3]], ip[loc[4]:loc[5]])
	if err != nil {
		return nil, err
	}
	if uint64(end)-uint64(start) >= uint64(maxTotal) {
		return nil, fmt.Errorf("IP range %q exceeds maximum of %d hosts", ip, maxTotal)
	}

	prefix := ip[:loc[0]]
	suffix := ip[loc[1]:]

	var results []string
	for i := start; ; i++ {
		if *total >= maxTotal {
			return nil, fmt.Errorf("IP range %q exceeds maximum of %d hosts", ip, maxTotal)
		}
		current := fmt.Sprintf("%s%d%s", prefix, i, suffix)
		res, err := expandIPRangeRecursive(current, depth+1, total, maxDepth, maxTotal)
		if err != nil {
			return nil, err
		}
		results = append(results, res...)
		// 先判等再退出，避免 end 为 math.MaxInt 时 i++ 发生有符号整数溢出。
		if i == end {
			break
		}
	}
	return results, nil
}
