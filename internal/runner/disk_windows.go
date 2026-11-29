//go:build windows

package runner

func diskSpace(string) (free, total int64) { return 0, 0 }
