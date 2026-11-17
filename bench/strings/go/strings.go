package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func main() {
	n := 2000000
	if len(os.Args) > 1 {
		n, _ = strconv.Atoi(os.Args[1])
	}
	var buf strings.Builder
	for i := 0; i < n; i++ {
		buf.WriteString(strconv.Itoa(i))
		buf.WriteByte(',')
	}
	text := buf.String()
	parts := strings.Split(text, ",")
	total := 0
	for _, p := range parts {
		total += len(p)
	}
	joined := strings.Join(parts, ";")
	upper := strings.ToUpper(joined)
	hits := 0
	for i := 0; i < 100; i++ {
		if strings.Contains(upper, fmt.Sprintf(";%d;", n-1-i)) {
			hits++
		}
	}
	fmt.Printf("%d %d %d %d %d %d\n", len(text), len(parts), total, len(joined), len(upper), hits)
}
