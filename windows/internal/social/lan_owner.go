package social

// ownListeners keeps TCP listeners and hides the name of programs that belong
// to another account. javaPorts then counts them only as conflicts.
func ownListeners() ([]localListener, error) {
	all, err := localListeners()
	if err != nil {
		return nil, err
	}
	own := map[int]bool{}
	var out []localListener
	for _, l := range all {
		if l.Proto != "tcp" {
			continue
		}
		mine, ok := own[l.PID]
		if !ok {
			mine = l.PID > 0 && ownProcess(l.PID)
			own[l.PID] = mine
		}
		if !mine {
			l.Process = ""
		}
		out = append(out, l)
	}
	return out, nil
}
