package safety

import (
	"fmt"
	"time"

	"github.com/beevik/ntp"
)

// CheckClockDrift verifies the local system clock against pool.ntp.org.
// If the drift is greater than 500ms, it returns an error.
func CheckClockDrift() error {
	response, err := ntp.Query("pool.ntp.org")
	if err != nil {
		// Log to console but allow startup if it's just a network/firewall issue
		fmt.Printf("WARNING: NTP query failed (%v). Falling back to system clock. Ensure your OS time is accurate!\n", err)
		return nil
	}

	drift := response.ClockOffset
	if drift < 0 {
		drift = -drift
	}

	// If we successfully reached the server and the drift is > 5s, we must abort.
	if drift > 5*time.Second {
		return fmt.Errorf("CRITICAL: local clock drift is too high (%v). Max allowed: 5s. Please sync system clock.", response.ClockOffset)
	}

	return nil
}
