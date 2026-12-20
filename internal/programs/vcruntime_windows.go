package programs

import "golang.org/x/sys/windows/registry"

// CheckVC returns an error when this PC lacks the Visual C++ runtime the programs need.
func CheckVC() error {
	var have [3]uint64
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\VisualStudio\14.0\VC\Runtimes\X64`, registry.QUERY_VALUE)
	if err == nil {
		defer k.Close()
		if on, _, err := k.GetIntegerValue("Installed"); err == nil && on == 1 {
			for i, name := range []string{"Major", "Minor", "Bld"} {
				have[i], _, _ = k.GetIntegerValue(name)
			}
		}
	}
	return vcProblem(have)
}
