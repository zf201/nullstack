package deploy

import "slices"

// overlap is how many lines have to be the same to find a place in a log again. Most lines
// have a time, so far fewer would do.
const overlap = 20

// Newer returns the lines of now that came after those of before: both are the end of the
// same log, asked for at two times. found is false if they have nothing in common, because
// more was written in between than now holds.
func Newer(before, now []string) (lines []string, found bool) {
	if len(before) == 0 {
		return now, true
	}
	known := before[max(0, len(before)-overlap):]
	// From the end, so that lines which repeat are not shown twice.
	for end := len(now); end > 0; end-- {
		n := min(end, len(known)) // fewer if now begins just before the place
		if slices.Equal(now[end-n:end], known[len(known)-n:]) {
			return now[end:], true
		}
	}
	return now, false
}
