package ui

import (
	"fmt"
	"strings"
	"time"
)

// ProgressBar desenha "  [████░░░░] 45%  3,1 / 7,0 GB  28 MB/s".
func ProgressBar(label string) func(done, total int64) {
	start := time.Now()
	return func(done, total int64) {
		const n = 30
		frac := 0.0
		if total > 0 {
			frac = float64(done) / float64(total)
		}
		filled := int(frac * n)
		var bar strings.Builder
		for i := 0; i < n; i++ {
			if i < filled {
				bar.WriteString(lerp(gFrom, gTo, float64(i)/n).fg("█"))
			} else {
				bar.WriteString(cActive.fg("░"))
			}
		}
		speed := float64(done) / time.Since(start).Seconds() / (1 << 20)
		// arquivo pequeno (o proprio open-llms) aparece em MB
		div, unit := float64(1<<30), " GB"
		if total > 0 && total < 1<<30 {
			div, unit = 1<<20, " MB"
		}
		tot := "?"
		if total > 0 {
			tot = gb(float64(total) / div)
		}
		fmt.Printf("\r  %s %s %s  %s %s  %s   ", Dim(label), bar.String(), cText.fg(fmt.Sprintf("%3.0f%%", frac*100)),
			cText2.fg(gb(float64(done)/div)+" / "+tot+unit), "", Dim(fmt.Sprintf("%.0f MB/s", speed)))
	}
}

func gb(x float64) string { return strings.Replace(fmt.Sprintf("%.1f", x), ".", ",", 1) }
