package config

import (
	"strconv"
	"strings"
)

// CalculateBatches partitions a slice of servers into batches according to serial configuration.
// serial can be an int, string (e.g. "30%"), or slice of items.
// If serial is nil or not specified, all servers are placed in a single batch.
func CalculateBatches(servers []Server, serial interface{}) [][]Server {
	if len(servers) == 0 {
		return [][]Server{}
	}
	if serial == nil {
		return [][]Server{servers}
	}

	total := len(servers)
	var batchSizes []int

	switch v := serial.(type) {
	case []interface{}:
		for _, item := range v {
			size := parseSingleBatchSize(item, total)
			if size > 0 {
				batchSizes = append(batchSizes, size)
			}
		}
	case []int:
		for _, item := range v {
			if item > 0 {
				batchSizes = append(batchSizes, item)
			}
		}
	default:
		size := parseSingleBatchSize(v, total)
		if size > 0 {
			batchSizes = append(batchSizes, size)
		}
	}

	if len(batchSizes) == 0 {
		return [][]Server{servers}
	}

	var batches [][]Server
	idx := 0
	patternIdx := 0

	for idx < total {
		size := batchSizes[patternIdx]
		if patternIdx < len(batchSizes)-1 {
			patternIdx++
		}
		end := idx + min(size, total-idx)
		batches = append(batches, servers[idx:end])
		idx = end
	}

	return batches
}

func parseSingleBatchSize(item interface{}, total int) int {
	if item == nil {
		return 0
	}
	switch v := item.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case int32:
		return int(v)
	case float64:
		return int(v)
	case string:
		str := strings.TrimSpace(v)
		if strings.HasSuffix(str, "%") {
			pctStr := strings.TrimSpace(strings.TrimSuffix(str, "%"))
			pct, err := strconv.ParseFloat(pctStr, 64)
			if err != nil || pct <= 0 {
				return 0
			}
			calculated := int(float64(total) * pct / 100.0)
			if calculated < 1 && total > 0 {
				calculated = 1
			}
			return calculated
		}
		num, err := strconv.Atoi(str)
		if err == nil {
			return num
		}
	}
	return 0
}
