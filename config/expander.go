package config

import (
	"fmt"
	"regexp"
	"strconv"
)

// expandIPRange handles [1-10] syntax in IP addresses, supporting multiple ranges recursively.
// It includes safety limits to prevent resource exhaustion.
func expandIPRange(ip string) []string {
	const (
		maxDepth = 5    // Maximum nested ranges
		maxTotal = 1000 // Maximum IPs generated from one pattern
	)
	var totalCount int
	return expandIPRangeRecursive(ip, 0, &totalCount, maxDepth, maxTotal)
}

func expandIPRangeRecursive(ip string, depth int, total *int, maxDepth, maxTotal int) []string {
	if depth > maxDepth || *total >= maxTotal {
		return []string{ip}
	}

	re := regexp.MustCompile(`\[(\d+)-(\d+)\]`)
	loc := re.FindStringIndex(ip)
	if loc == nil {
		if *total < maxTotal {
			*total++
			return []string{ip}
		}
		return nil
	}

	match := re.FindStringSubmatch(ip)
	start, _ := strconv.Atoi(match[1])
	end, _ := strconv.Atoi(match[2])
	if start > end {
		return []string{ip}
	}

	prefix := ip[:loc[0]]
	suffix := ip[loc[1]:]

	var results []string
	for i := start; i <= end; i++ {
		if *total >= maxTotal {
			break
		}
		// Generate one iteration and recursively process the rest
		current := fmt.Sprintf("%s%d%s", prefix, i, suffix)
		res := expandIPRangeRecursive(current, depth+1, total, maxDepth, maxTotal)
		results = append(results, res...)
	}
	return results
}
