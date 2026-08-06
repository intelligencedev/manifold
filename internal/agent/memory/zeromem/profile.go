package zeromem

import (
	"regexp"
	"strconv"
	"strings"
)

// AnswerType characterizes the structural requirements of the requested
// evidence (paper eq 6).
type AnswerType int

const (
	AnswerPerson AnswerType = iota
	AnswerTime
	AnswerPlace
	AnswerNumber
	AnswerList
	AnswerBoolean
	AnswerEntity
	AnswerOpen
)

// RecencyPref biases temporal selection toward the earliest or latest state.
type RecencyPref int

const (
	RecencyNone RecencyPref = iota
	RecencyEarliest
	RecencyLatest
)

// TemporalCues carries the query's temporal constraints.
type TemporalCues struct {
	// Ranges are admissible unix-second ranges parsed from explicit dates.
	Ranges [][2]int64
	Prefer RecencyPref
	// Mentions are raw cue strings, kept for lexical matching.
	Mentions []string
}

// BoundaryKind selects the admissible interaction scope.
type BoundaryKind int

const (
	BoundarySessionOrdinal BoundaryKind = iota
	BoundaryLastSession
)

// Boundary restricts evidence to one session.
type Boundary struct {
	Kind    BoundaryKind
	Ordinal int
}

// QueryProfile is the lightweight deterministic profile of paper eq 6:
// {subject, keywords, answer-type, temporal-cues, boundary}. It is built from
// the query and metadata only, with no LLM involvement.
type QueryProfile struct {
	// Subjects are canonical entity names anchoring the query.
	Subjects   []string
	Keywords   []string
	AnswerType AnswerType
	Temporal   TemporalCues
	Boundary   *Boundary
	// Phrases are verbatim strings for exact matching: names, dates, numbers,
	// quotes.
	Phrases     []string
	Aggregation bool
}

var (
	reAggregation = regexp.MustCompile(`\b(how many times|how often|every time|all the|list all|which all|both|each time)\b`)
	reBoundary    = regexp.MustCompile(`\b(first|second|third|fourth|fifth|last|latest|previous)\s+(conversation|session|chat)\b`)
)

// BuildProfile derives the deterministic query profile.
func BuildProfile(query string, ner EntityExtractor) QueryProfile {
	lower := strings.ToLower(query)
	entities := ner.Extract(query)

	var subjects, phrases []string
	for _, e := range entities {
		if e.Kind == EntityNamed {
			subjects = append(subjects, e.Canon)
		}
		switch e.Kind {
		case EntityNamed, EntityDate, EntityNumber, EntityQuote:
			phrases = append(phrases, e.Canon)
		}
	}

	return QueryProfile{
		Subjects:    subjects,
		Keywords:    contentTokens(query),
		AnswerType:  classifyAnswerType(lower),
		Temporal:    temporalCues(lower, entities),
		Boundary:    detectBoundary(lower),
		Phrases:     phrases,
		Aggregation: reAggregation.MatchString(lower),
	}
}

func classifyAnswerType(lower string) AnswerType {
	starts := func(p string) bool { return strings.HasPrefix(lower, p) }
	switch {
	case starts("who"):
		return AnswerPerson
	case starts("when"), strings.Contains(lower, "what year"), strings.Contains(lower, "what date"),
		strings.Contains(lower, "what time"), strings.Contains(lower, "how long ago"):
		return AnswerTime
	case starts("where"):
		return AnswerPlace
	case strings.Contains(lower, "how many"), strings.Contains(lower, "how much"), strings.Contains(lower, "how old"):
		return AnswerNumber
	case strings.Contains(lower, "list "), strings.Contains(lower, "what are"),
		strings.Contains(lower, "which are"), strings.Contains(lower, "name all"):
		return AnswerList
	}
	for _, p := range []string{"is ", "are ", "was ", "were ", "did ", "does ", "do ", "has ", "have ", "can ", "will ", "would "} {
		if starts(p) {
			return AnswerBoolean
		}
	}
	if starts("what") || starts("which") || starts("whose") {
		return AnswerEntity
	}
	return AnswerOpen
}

func detectBoundary(lower string) *Boundary {
	c := reBoundary.FindStringSubmatch(lower)
	if c == nil {
		return nil
	}
	switch c[1] {
	case "first":
		return &Boundary{Kind: BoundarySessionOrdinal, Ordinal: 0}
	case "second":
		return &Boundary{Kind: BoundarySessionOrdinal, Ordinal: 1}
	case "third":
		return &Boundary{Kind: BoundarySessionOrdinal, Ordinal: 2}
	case "fourth":
		return &Boundary{Kind: BoundarySessionOrdinal, Ordinal: 3}
	case "fifth":
		return &Boundary{Kind: BoundarySessionOrdinal, Ordinal: 4}
	default:
		return &Boundary{Kind: BoundaryLastSession}
	}
}

func temporalCues(lower string, entities []Entity) TemporalCues {
	var cues TemporalCues
	for _, e := range entities {
		if e.Kind != EntityDate {
			continue
		}
		cues.Mentions = append(cues.Mentions, e.Canon)
		if r, ok := parseDateRange(e.Canon); ok {
			cues.Ranges = append(cues.Ranges, r)
		}
	}
	switch {
	case strings.Contains(lower, "most recent"), strings.Contains(lower, "latest"), strings.Contains(lower, "last time"):
		cues.Prefer = RecencyLatest
	case strings.Contains(lower, "first time"), strings.Contains(lower, "originally"), strings.Contains(lower, "initially"):
		cues.Prefer = RecencyEarliest
	}
	for _, marker := range []string{"yesterday", "last week", "last month", "last year", "recently", "earlier"} {
		if strings.Contains(lower, marker) {
			cues.Mentions = append(cues.Mentions, marker)
			if cues.Prefer == RecencyNone {
				cues.Prefer = RecencyLatest
			}
		}
	}
	return cues
}

// daysFromCivil converts a civil date to days since the Unix epoch (Howard
// Hinnant's algorithm).
func daysFromCivil(y int64, m, d uint32) int64 {
	if m <= 2 {
		y--
	}
	var era int64
	if y >= 0 {
		era = y / 400
	} else {
		era = (y - 399) / 400
	}
	yoe := y - era*400
	mp := (int64(m) + 9) % 12
	doy := (153*mp+2)/5 + int64(d) - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

func civilTS(y int64, m, d uint32) int64 {
	return daysFromCivil(y, m, d) * 86400
}

func monthNum(name string) (uint32, bool) {
	name = strings.ToLower(name)
	if len(name) > 3 {
		name = name[:3]
	}
	switch name {
	case "jan":
		return 1, true
	case "feb":
		return 2, true
	case "mar":
		return 3, true
	case "apr":
		return 4, true
	case "may":
		return 5, true
	case "jun":
		return 6, true
	case "jul":
		return 7, true
	case "aug":
		return 8, true
	case "sep":
		return 9, true
	case "oct":
		return 10, true
	case "nov":
		return 11, true
	case "dec":
		return 12, true
	}
	return 0, false
}

func daysInMonth(y int64, m uint32) uint32 {
	switch m {
	case 1, 3, 5, 7, 8, 10, 12:
		return 31
	case 4, 6, 9, 11:
		return 30
	default:
		if (y%4 == 0 && y%100 != 0) || y%400 == 0 {
			return 29
		}
		return 28
	}
}

var (
	reRangeISO = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})$`)
	reRangeMDY = regexp.MustCompile(`^([a-z]+)\.?\s+(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?$`)
	reRangeDMY = regexp.MustCompile(`^(\d{1,2})(?:st|nd|rd|th)?\s+([a-z]+)\.?(?:\s+(\d{4}))?$`)
	reRangeMY  = regexp.MustCompile(`^([a-z]+)\.?\s+(\d{4})$`)
	reRangeY   = regexp.MustCompile(`^((?:19|20)\d{2})$`)
)

// parseDateRange parses a date mention into an inclusive unix range at its
// precision. Dayless or yearless mentions fall back to lexical matching only.
func parseDateRange(s string) ([2]int64, bool) {
	if c := reRangeISO.FindStringSubmatch(s); c != nil {
		y, _ := strconv.ParseInt(c[1], 10, 64)
		m, _ := strconv.ParseUint(c[2], 10, 32)
		d, _ := strconv.ParseUint(c[3], 10, 32)
		t := civilTS(y, uint32(m), uint32(d))
		return [2]int64{t, t + 86399}, true
	}
	if c := reRangeMDY.FindStringSubmatch(s); c != nil {
		if m, ok := monthNum(c[1]); ok {
			d, err := strconv.ParseUint(c[2], 10, 32)
			if err == nil && d >= 1 && d <= 31 {
				if c[3] == "" {
					return [2]int64{}, false // yearless: lexical match only
				}
				y, _ := strconv.ParseInt(c[3], 10, 64)
				t := civilTS(y, m, uint32(d))
				return [2]int64{t, t + 86399}, true
			}
		}
	}
	if c := reRangeDMY.FindStringSubmatch(s); c != nil {
		if m, ok := monthNum(c[2]); ok {
			d, err := strconv.ParseUint(c[1], 10, 32)
			if err == nil && d >= 1 && d <= 31 {
				if c[3] == "" {
					return [2]int64{}, false
				}
				y, _ := strconv.ParseInt(c[3], 10, 64)
				t := civilTS(y, m, uint32(d))
				return [2]int64{t, t + 86399}, true
			}
		}
	}
	if c := reRangeMY.FindStringSubmatch(s); c != nil {
		if m, ok := monthNum(c[1]); ok {
			y, _ := strconv.ParseInt(c[2], 10, 64)
			return [2]int64{civilTS(y, m, 1), civilTS(y, m, daysInMonth(y, m)) + 86399}, true
		}
	}
	if c := reRangeY.FindStringSubmatch(s); c != nil {
		y, _ := strconv.ParseInt(c[1], 10, 64)
		return [2]int64{civilTS(y, 1, 1), civilTS(y, 12, 31) + 86399}, true
	}
	return [2]int64{}, false
}
