package lib

import (
	"fmt"
	"strconv"
)

func validateSystemID(id string) error {
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		return fmt.Errorf("invalid system ID %q: must be numeric", id)
	}
	return nil
}

// validateSerial rejects serial numbers that could alter a URL path.
func validateSerial(s string) error {
	if s == "" || len(s) > 64 {
		return fmt.Errorf("invalid serial number %q", s)
	}
	for _, r := range s {
		ok := r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_'
		if !ok {
			return fmt.Errorf("invalid serial number %q: only letters, digits, - and _ are allowed", s)
		}
	}
	return nil
}
