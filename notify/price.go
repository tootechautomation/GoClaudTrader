package notify

import (
	"fmt"
	"strings"
)

// ShortPrice writes a price for a phone message: 65000 as 65k and 63512 as 63.51k.
// Prices under 1,000 are left to six significant figures.
func ShortPrice(p float64) string {
	if p < 1000 {
		return fmt.Sprintf("%.6g", p)
	}
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", p/1000), "0"), ".") + "k"
}
