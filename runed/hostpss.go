package runed

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// hostPssKiB is what a turn costs the host, in KiB: the proportional set size
// of QEMU and of both virtiofsd processes, summed. All three map the guest's
// memory file, so their RSS counts those pages once each; PSS splits a shared
// page between its mappers, so the sum counts it once. A process that has gone
// contributes nothing, and 0 means no process could be read.
func hostPssKiB(pids []int) int64 {
	var total int64
	for _, pid := range pids {
		f, err := os.Open(fmt.Sprintf("/proc/%d/smaps_rollup", pid))
		if err != nil {
			continue
		}
		total += pssOf(bufio.NewScanner(f))
		_ = f.Close() // read-only /proc file
	}
	return total
}

// pssOf reads the `Pss:` line of a smaps_rollup file.
func pssOf(sc *bufio.Scanner) int64 {
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), "Pss:")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			return 0
		}
		kib, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			return 0
		}
		return kib
	}
	return 0
}
