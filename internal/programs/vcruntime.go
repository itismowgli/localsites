package programs

import "fmt"

// vcNeeded is the oldest Microsoft Visual C++ runtime the programs in Catalog run with (Apache asks for the newest).
var vcNeeded = [3]uint64{14, 52, 37029}

const vcURL = "https://aka.ms/vc14/vc_redist.x64.exe"

// vcProblem says what to do when the installed runtime ({0,0,0}: none) is too old.
func vcProblem(have [3]uint64) error {
	for i, n := range vcNeeded {
		if have[i] > n {
			return nil
		}
		if have[i] < n {
			return fmt.Errorf("Apache, PHP and MySQL need Microsoft's Visual C++ runtime %d.%d or newer. Install it from %s, then run this again", vcNeeded[0], vcNeeded[1], vcURL)
		}
	}
	return nil
}
