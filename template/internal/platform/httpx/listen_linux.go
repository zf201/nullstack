package httpx

// reusePort is SO_REUSEPORT, which package syscall lacks for some processors. It has this
// number on amd64 and arm64.
const reusePort = 0xf
