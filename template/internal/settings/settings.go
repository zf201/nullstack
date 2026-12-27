// Package settings holds the values a project may want to change and that are the
// same on every server. Values that differ per server, and secrets, come from the
// environment: see platform/config.
//
// Production does not start before you have set MailFrom, and for the backups AlertEmail
// and BackupPublicKey, or UsesBackups to false.
package settings

import "time"

// Stopping the app takes at most ShutdownTimeout for requests, then
// JobShutdownTimeout and JobInterruptTimeout for jobs, then DatabaseCloseTimeout:
// 17 seconds in all. What starts the app must wait longer than that before it
// kills it.

// Time
const (
	// TimeZone is where the people who use the app live. It decides which day it is,
	// and when daily jobs run. Times are shown in the zone of each reader.
	TimeZone = "Europe/Ljubljana"
)

// Web server
const (
	// MaxBodyBytes limits a request body, unless the operation sets its own limit.
	MaxBodyBytes = 1 << 20 // 1 MB
	// RequestReadTimeout is how long a request body may take to arrive, such as a file from
	// a phone with a bad connection, unless the operation sets its own BodyReadTimeout. When
	// the app stops, ShutdownTimeout cuts off an upload that needs longer than that.
	RequestReadTimeout = 30 * time.Second
	// ShutdownTimeout is how long open requests may take to finish when the app stops.
	ShutdownTimeout = 8 * time.Second
)

// Database
const (
	// DatabaseConns is the most connections the app holds, besides one on which it
	// hears of new jobs; shared hosting allows few.
	DatabaseConns = 5
	// DatabaseConnectTimeout is how long the app waits for the database to answer.
	DatabaseConnectTimeout = 10 * time.Second
	// DatabaseStatementTimeout is how long one SQL statement of the app may take,
	// so that a slow one does not hold a connection for good. It is not for
	// migrations. A job that needs longer runs SET LOCAL statement_timeout first, in
	// its transaction. With a very large job table it also cuts off the nightly rebuild
	// of River's indexes. River then logs "Found reindex artifact" each night, and
	// skips that index until the leftover one, which ends in _ccnew, is dropped.
	DatabaseStatementTimeout = 30 * time.Second
	// DatabaseLockTimeout is how long a migration waits for a table that is in use.
	// Meanwhile everyone else who wants the table waits behind it, so the migration
	// gives up and is undone.
	DatabaseLockTimeout = 5 * time.Second
	// DatabaseCloseTimeout is how long the app waits at its end for connections
	// that a request or job has not given back.
	DatabaseCloseTimeout = 2 * time.Second
)

// Jobs
const (
	// JobWorkers is how many jobs run at the same time. Each may hold a database
	// connection, and requests need some too.
	JobWorkers = 2
	// JobTimeout is how long one attempt at a job may take.
	JobTimeout = time.Minute
	// JobRescueAfter is how old an attempt must be before its job counts as left
	// behind by an app that crashed. It has to be longer than JobTimeout, or jobs
	// that still run would be started twice. River looks for such jobs every 30
	// seconds and needs up to 7 more to start one again. So after a crash a job
	// waits at most about 130 seconds, or longer if it had failed before.
	JobRescueAfter = JobTimeout + 30*time.Second
	// JobRetention is how long finished jobs are kept. By them the app knows which
	// regular jobs it has run, so it has to be longer than the time between two runs.
	JobRetention = 8 * 24 * time.Hour
	// JobKeyRetention is how long jobs.InsertOnceTx remembers a key. More than a year, so
	// that a key for each year works too.
	JobKeyRetention = 400 * 24 * time.Hour
	// JobShutdownTimeout is how long running jobs may take to finish when the app
	// stops. After it they are interrupted, to run again later.
	JobShutdownTimeout = 5 * time.Second
	// JobInterruptTimeout is how long interrupted jobs may take to return.
	JobInterruptTimeout = 2 * time.Second
)

// Cache
const (
	// CacheStore is where cached values are kept: "postgres", "memory", which is in the
	// app, so each copy of it has its own, or "redis", at the address in REDIS_URL.
	CacheStore = "postgres"
	// CacheTimeout is how long one call of the cache's store may take.
	CacheTimeout = 500 * time.Millisecond
	// CacheMemoryEntries and CacheMemoryBytes limit the memory cache, which counts
	// keys and values. The least recently used entries go first.
	CacheMemoryEntries = 10_000
	CacheMemoryBytes   = 64 << 20 // 64 MB
	// CacheRedisConns is the most connections the app holds to Redis; shared
	// hosting allows few, and each takes memory.
	CacheRedisConns = 5
	// CacheCleanInterval is how often expired entries are removed from Postgres,
	// and CacheCleanBatch how many rows one statement removes.
	CacheCleanInterval = time.Hour
	CacheCleanBatch    = 1000
	// CacheWarnInterval is how often at most a failing cache is logged.
	CacheWarnInterval = time.Minute
)

// Mail
const (
	// UsesSMTP says how mail leaves the app. If true, through the mail server of
	// SMTP_URL. If false, through the API of a mail service with MAIL_API_KEY: write
	// its sender in cmd/app/mail.go. The tests of SMTP are skipped then.
	UsesSMTP = true
	// MailFrom is the sender of the app's mail, alone or as Name <address>. News for the
	// people who run the app goes to this address too. Production refuses an example.
	MailFrom = "Nullapp <app@example.com>"
	// MailTimeout is how long sending one message may take.
	MailTimeout = 30 * time.Second
)

// Backups of the database
const (
	// UsesBackups says whether production backs up the database every day, into the bucket
	// of the BACKUP_ settings. If false, there are no backups, those settings are not
	// needed, and the tests of backups are skipped.
	UsesBackups = true
	// AlertEmail is who gets a mail when a backup fails, or when the last good one is too
	// old. Better a person than the address of the app.
	AlertEmail = ""
	// BackupPublicKey is what the backups are encrypted with. null backup keygen makes it;
	// it is long, and starts with age1pq1. It is no secret, but the private key that
	// belongs to it never goes into the project or to a server.
	BackupPublicKey = ""
	// BackupName is what the name of each backup starts with. The host of BASE_URL
	// follows, because the app counts only its own backups.
	BackupName = "nullapp"
	// BackupTime is when the daily backup is made. Between 1:00 and 3:00 the clocks
	// change on some Sundays. BackupCheckTime is when the app looks whether the last
	// good one is older than BackupMaxAge.
	BackupTime      = "04:00"
	BackupCheckTime = "09:00"
	BackupMaxAge    = 48 * time.Hour
	// BackupTimeout is how long one attempt at a backup may take. If the app crashes
	// during one, the next attempt also waits this long. Meanwhile pg_dump holds a
	// database connection besides those of DatabaseConns, and one of JobWorkers.
	BackupTimeout = time.Hour
	// The days for which null backup rules --set tells the bucket to keep the backups
	// in each folder.
	BackupDailyDays  = 7
	BackupWeeklyDays = 70
	BackupOtherDays  = 70
	// BackupReplacedDays is how long a bucket that keeps versions of its files has those
	// that were replaced or deleted.
	BackupReplacedDays = 7
	// BackupsKept is how many backups of deploys stay in a folder on the server. A deploy
	// makes one before it changes the tables, also if UsesBackups is false. Each is as
	// large as the data, packed. It must be at least 1. What a person makes there with
	// "app backup --keep" does not count, and stays until they delete it.
	BackupsKept = 7
)

// BackupWithoutRows are the tables whose rows are not in a backup: what is of use only
// for a moment, or would let whoever has the backup sign in. The tables themselves are.
// River's river_job stays with all of its rows: pg_dump cannot leave out only the
// finished jobs, and those that still wait belong to the data.
var BackupWithoutRows = []string{
	"cache_entries",
	// With these, whoever has a backup could sign in, or bring back a session that ended.
	"sessions",
	"sign_in_limits",
	"sign_in_requests",
	// Which copy of the app does what at this moment.
	"river_leader",
	"river_notification",
}

// S3-compatible storage
const (
	// StoragePartSize is how much of a file is in memory while it is uploaded. A file
	// has at most 10,000 parts, which makes 78 GB.
	StoragePartSize = 8 << 20 // 8 MB
	// StorageTimeout is how long one part, or another request, may take.
	StorageTimeout = 2 * time.Minute
	// StorageAbortTimeout is how long an upload may take to clean up after itself when
	// it fails, and StorageStopTimeout the same while the app stops, which has to be
	// shorter than JobInterruptTimeout.
	StorageAbortTimeout = 30 * time.Second
	StorageStopTimeout  = time.Second
)

// Log file, when LOG_FILE is set. It takes at most LogFileSize * LogFiles of disk.
const (
	// LogFileSize is how large the file may get before a new one is started.
	LogFileSize = 5 << 20 // 5 MB
	// LogFiles is how many files are kept: app.log, app.log.1 and app.log.2.
	LogFiles = 3
)

// Signing in
const (
	// AppName is what mails call the app. The web app has it in web/src/lib/app.ts.
	AppName = "Nullapp"
	// SignInCodeTTL is how long a code works, from the moment its mail is sent.
	SignInCodeTTL = 10 * time.Minute
	// SignInCodeAttempts is how often somebody may type a code before it is used up.
	// Of the 32^8 codes that is so few that nobody guesses one, also not with all the
	// codes that the limits below allow.
	SignInCodeAttempts = 5
	// SignInMailPeriod is the time in which only so many mails with codes are sent:
	SignInMailPeriod = 30 * time.Minute
	// - to one address for one person, who is known by the network or the browser,
	SignInMailsPerPerson = 5
	// - to one address for all networks. Whoever has many networks can use it up, so
	// it does not count for a browser in which the address has signed in before,
	SignInMailsPerAddress = 12
	// - to all addresses for one network, which can be a whole office.
	SignInMailsPerNetwork = 40
	// - and for one site, which is up to 65536 networks of IPv6.
	SignInMailsPerSite = 120
	// SignInMailsPerHour is after how many mails in an hour, in the whole app, only
	// people with an account still get one. Then nobody new can sign up, so an app in
	// which more people ask for a code in an hour has to raise it. It has to be below
	// what the mail server allows.
	SignInMailsPerHour = 200
	// SessionIdle is how long somebody stays signed in without using the app, and
	// SessionLongest how long at most.
	SessionIdle    = 7 * 24 * time.Hour
	SessionLongest = 30 * 24 * time.Hour
	// SessionTouch is how often at most the last use of a session is written down.
	SessionTouch = 5 * time.Minute
	// KnownBrowserAge is how long a browser is known after somebody signed in there.
	KnownBrowserAge = 365 * 24 * time.Hour
	// SignInCleanInterval is how often what has expired is removed.
	SignInCleanInterval = time.Hour
)

// AllowedEmailDomains makes this an internal app: only addresses at these domains, such as
// "example.com", can sign up and sign in. If it is empty, everybody can. A subdomain needs
// its own entry. Who is signed in when a domain is taken out stays so until the session ends.
var AllowedEmailDomains = []string{}

// Lists
const (
	// PageSize is how many entries a list returns at a time.
	PageSize = 50
)

// Other addresses from which the web app may load, besides its own, such as
// "https://cdn.example.com". Browsers block everything else.
var (
	ExtraScriptSources  []string
	ExtraStyleSources   []string
	ExtraFontSources    []string
	ExtraImageSources   []string
	ExtraConnectSources []string // for fetch and WebSocket
)

// AllowedOrigins are the other sites whose pages may call the API with the user's
// cookies, as exact origins such as "https://app.example.com". Without any, CORS is off.
// Only for this computer http:// works too, such as "http://localhost:3000", and
// production ignores those.
var AllowedOrigins []string

// Browser protections
const (
	// HSTSMaxAge is how long browsers remember to use only https for this host, in
	// production. It cannot be taken back sooner, so a host must keep https.
	HSTSMaxAge = 365 * 24 * time.Hour
	// CORSAllowedHeaders are the request headers that sites in AllowedOrigins may
	// send, besides those that browsers always allow.
	CORSAllowedHeaders = "Content-Type, X-User-Id"
	// CORSMaxAge is how long browsers may remember what such a site may do.
	CORSMaxAge = 10 * time.Minute
)

// Development
const (
	// MinPackageAge is how old an npm package must be, also one that another brings
	// along. Attacks usually sit in fresh releases.
	MinPackageAge = 7 * 24 * time.Hour
)
