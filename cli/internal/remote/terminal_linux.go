package remote

const (
	getState = 0x5401 // TCGETS
	setState = 0x5404 // TCSETSF: after the output is written, and without waiting input
)
