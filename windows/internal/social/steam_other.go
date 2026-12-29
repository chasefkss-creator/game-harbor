//go:build android || (!windows && !linux)

package social

func localSteam() ([]string, string) { return nil, "" }
