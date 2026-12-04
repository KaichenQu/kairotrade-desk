package scan

import "strings"

// FailureOp strips query values and admits only known operation names.
func FailureOp(method, path string) string {
	path, _, _ = strings.Cut(path, "?")
	switch path {
	case "strategies", "strategy_signals", "scan_runs", "scan_hot_lists",
		"rpc/apply_strategy_run", "rpc/seed_builtin_strategy", "rpc/replace_scan_run", "rpc/scan_month_cost", "rpc/reserve_scan_comment", "rpc/settle_scan_comment":
		return method + " " + path
	}
	return method + " other"
}
