//go:build !windows

package extensiondeploy

// Non-Windows builds exist only for portable archive/filesystem tests. The
// deployer executable is Windows-only.
func checkLocalVolume(string) error { return nil }
func checkNoReparse(string) error   { return nil }
