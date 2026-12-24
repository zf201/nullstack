package httpx

import (
	"fmt"
	"regexp"
	"strconv"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/validation"
)

// This file holds what people read when Huma refuses their input. Huma's own
// texts are for programmers. These stand below a field of a form, or after its
// name, so they start in lower case and have no full stop.

// Huma makes some of its texts when an operation is registered, so these have to
// be in place before. A %.0s swallows a part that is for programmers: without it
// Go would add that part at the end.
func init() {
	huma.ErrorFormatter = formatMessage

	validation.MsgUnexpectedProperty = "is not a known field"
	validation.MsgExpectedRFC3339DateTime = "must be a date and time, such as 2026-01-31T09:30:00Z"
	validation.MsgExpectedRFC1123DateTime = "must be a date and time, such as Sat, 31 Jan 2026 09:30:00 GMT"
	validation.MsgExpectedRFC3339Date = "must be a date, such as 2026-01-31"
	validation.MsgExpectedRFC3339Time = "must be a time, such as 09:30:00"
	validation.MsgExpectedDuration = "must be a length of time, such as 1h30m%.0s"
	validation.MsgExpectedRFC5322Email = "must be an email address, such as ana@example.com%.0s"
	validation.MsgExpectedRFC5322EmailBare = "must be an email address, such as ana@example.com"
	validation.MsgExpectedRFC5890Hostname = "must be a host name, such as www.example.com"
	validation.MsgExpectedRFC2673IPv4 = "must be an IPv4 address, such as 192.0.2.1"
	validation.MsgExpectedRFC2373IPv6 = "must be an IPv6 address, such as 2001:db8::1"
	validation.MsgExpectedRFCIPAddr = "must be an IP address, such as 192.0.2.1"
	validation.MsgExpectedRFC3986URI = webAddress + "%.0s"
	validation.MsgExpectedRFC3986AbsoluteURI = "must be a complete address, such as https://example.com"
	validation.MsgExpectedRFC4122UUID = "must be an ID, such as 123e4567-e89b-12d3-a456-426614174000%.0s"
	validation.MsgExpectedRFC6570URITemplate = "must be an address template, such as /items/{id}"
	validation.MsgExpectedRFC6901JSONPointer = "must be a JSON pointer, such as /items/0"
	validation.MsgExpectedRFC6901RelativeJSONPointer = "must be a relative JSON pointer, such as 1/name"
	validation.MsgExpectedRegexp = "must be a regular expression%.0s"
	validation.MsgExpectedBase64String = "must be base64 text"

	validation.MsgExpectedString = "must be text"
	validation.MsgExpectedNumber = number
	validation.MsgExpectedInteger = wholeNumber
	validation.MsgExpectedBoolean = trueOrFalse
	validation.MsgExpectedArray = "must be a list"
	validation.MsgExpectedObject = "must be an object"
	validation.MsgExpectedNull = "must be null"

	validation.MsgExpectedOneOf = "must be one of: %s"
	validation.MsgExpectedConst = "must be %v"
	validation.MsgExpectedMinimumNumber = "must be at least %v"
	validation.MsgExpectedExclusiveMinimumNumber = "must be more than %v"
	validation.MsgExpectedMaximumNumber = "must be at most %v"
	validation.MsgExpectedExclusiveMaximumNumber = "must be less than %v"
	validation.MsgExpectedNumberBeMultipleOf = "must be a multiple of %v"
	validation.MsgExpectedBePattern = "must be %s" // the operation's patternDescription
	validation.MsgExpectedMatchPattern = wrongFormat + "%.0s"
	validation.MsgExpectedMinLength = minLength
	validation.MsgExpectedMaxLength = maxLength
	validation.MsgExpectedMinItems = minItems
	validation.MsgExpectedMaxItems = maxItems
	validation.MsgExpectedArrayItemsUnique = "must not have the same entry twice"
	validation.MsgExpectedMinProperties = minProperties
	validation.MsgExpectedMaxProperties = maxProperties

	validation.MsgExpectedMatchAtLeastOneSchema = "has none of the allowed forms"
	validation.MsgExpectedMatchExactlyOneSchema = "has none of the allowed forms"
	validation.MsgExpectedNotMatchSchema = "has a value that is not allowed"
	validation.MsgExpectedPropertyNameInObject = isRequired
	validation.MsgExpectedResolvableSchemaRef = "cannot be checked%.0s"

	// The texts about a missing property stay as Huma has them, because only they
	// say which one is missing: see replaceMissing.
}

const (
	isRequired  = "is required"
	wrongFormat = "has the wrong format"
	webAddress  = "must be a web address, such as https://example.com"
	number      = "must be a number"
	wholeNumber = "must be a whole number"
	trueOrFalse = "must be true or false"

	minLength     = "must have at least %d characters"
	maxLength     = "must have at most %d characters"
	minItems      = "must have at least %d entries"
	maxItems      = "must have at most %d entries"
	minProperties = "must have at least %d fields"
	maxProperties = "must have at most %d fields"
)

// forOne has the texts for a limit of one.
var forOne = map[string]string{
	minLength:     "must not be empty",
	maxLength:     "must have at most 1 character",
	minItems:      "must not be empty",
	maxItems:      "must have at most 1 entry",
	minProperties: "must not be empty",
	maxProperties: "must have at most 1 field",
}

// formatMessage is Huma's fmt.Sprintf, with forms for one and without exponents
// in large numbers.
func formatMessage(text string, args ...any) string {
	if len(args) == 1 {
		if one, ok := forOne[text]; ok && args[0] == 1 {
			return one
		}
		if n, ok := args[0].(float64); ok {
			args = []any{strconv.FormatFloat(n, 'f', -1, 64)}
		}
	}
	return fmt.Sprintf(text, args...)
}

// missing finds the name of a missing field in Huma's message, and that of the
// field which makes it necessary, if there is one.
var missing = regexp.MustCompile(`^expected (?:required )?property (\S+) to be present(?: when (\S+) is present)?`)

// replaceMissing returns the missing field and the text for it.
func replaceMissing(message string) (field, text string, ok bool) {
	m := missing.FindStringSubmatch(message)
	switch {
	case m == nil:
		return "", "", false
	case m[2] != "":
		return m[1], "is required together with " + m[2], true
	}
	return m[1], isRequired, true
}

// fixed are texts that Huma holds in no variable, for parameters and files.
var fixed = []struct {
	huma *regexp.Regexp
	text string
}{
	{regexp.MustCompile(`^required \w+ parameter is missing$|^File required$|^At least one file is required$`), isRequired},
	{regexp.MustCompile(`^invalid integer$`), wholeNumber},
	{regexp.MustCompile(`^invalid float(ing value)?$`), number},
	{regexp.MustCompile(`^invalid boolean$`), trueOrFalse},
	{regexp.MustCompile(`^invalid date/time for format `), "must be a date and time in the right format"},
	{regexp.MustCompile(`^invalid url\.URL value$`), webAddress},
	{regexp.MustCompile(`^invalid value: `), wrongFormat},
	{regexp.MustCompile(`^invalid JSON: `), "must be JSON"},
	{regexp.MustCompile(`^unknown query parameter$`), "is not a known parameter"},
	{regexp.MustCompile(`^expected at most one value, `), "must have only one value"},
	{regexp.MustCompile(`^expected value to match exactly one schema but matched multiple$`), "has more than one of the allowed forms"},
	{regexp.MustCompile(`^Invalid mime type: `), "is a kind of file that is not accepted"},
	{regexp.MustCompile(`^Multiple files received `), "must be only one file"},
	{regexp.MustCompile(`^Failed to (open file|infer file media type)$`), "is a file that cannot be read"},
}

// replaceFixed returns message itself if it is none of these.
func replaceFixed(message string) string {
	for _, f := range fixed {
		if f.huma.MatchString(message) {
			return f.text
		}
	}
	return message
}
