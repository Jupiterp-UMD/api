package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
)

const (
	coursesTTL     time.Duration = 2 * time.Hour
	instructorsTTL time.Duration = 12 * time.Hour
	// Short so a bad snapshot ages out quickly: the scraper replaces this table
	// with a delete then an insert, and a request landing between the two
	// caches an empty list that breaks course search until it expires.
	departmentsTTL time.Duration = 15 * time.Minute
	sectionsTTL    time.Duration = 15 * time.Minute
	// Grade data changes once a term, when a new records request is fulfilled.
	gradesTTL time.Duration = 12 * time.Hour
	// Deliberately short. The cache is per Cloud Run instance with no
	// cross-instance invalidation, so a newly approved review would otherwise
	// appear on one refresh and vanish on the next depending on which instance
	// answered -- and the same reasoning applies to a reader's browser.
	reviewsTTL time.Duration = 60 * time.Second
)

// Views backing the /v0/grades/summary endpoint, selected by `groupBy`.
const (
	gradeSummaryByCourseTable     = "course_grades"
	gradeSummaryByTermTable       = "course_term_grades"
	gradeSummaryByInstructorTable = "course_instructor_grades"
	// As above, but also counting sections whose instructor was carried across
	// lecture groups rather than within one. See `instructor_source`.
	gradeSummaryByInstructorAllTable = "course_instructor_grades_all"
	// One row per instructor across every course they have taught. Backs the
	// headline GPA on a professor page.
	gradeSummaryByInstructorOverallTable = "instructor_grades"
	// One row per instructor per term. Backs the trend chart.
	gradeSummaryByInstructorTermTable = "instructor_term_grades"
	// One row per course per instructor per term. Backs a grade distribution
	// narrowed to a span of terms, and the comparison of a course's instructors
	// over that span.
	gradeSummaryByCourseInstructorTermTable = "course_instructor_term_grades"
)

// True for the views that carry instructor columns, and so can be filtered by
// instructor slug, id, or name.
func isInstructorSummary(table string) bool {
	switch table {
	case gradeSummaryByInstructorTable,
		gradeSummaryByInstructorAllTable,
		gradeSummaryByInstructorOverallTable,
		gradeSummaryByInstructorTermTable,
		gradeSummaryByCourseInstructorTermTable:
		return true
	}
	return false
}

// True for the views that have no `course_code` column, so a course filter
// cannot be applied to them.
//
// This matters because silently ignoring a course filter is worse than
// rejecting it: a caller asking for one professor's CMSC132 grades and
// receiving their average across everything has no way to tell.
func isCourselessSummary(table string) bool {
	return table == gradeSummaryByInstructorOverallTable ||
		table == gradeSummaryByInstructorTermTable
}

// True for the summary views that are computed per request, and so must be
// narrowed to one professor or course. The others are materialized.
func needsNarrowing(table string) bool {
	return table == gradeSummaryByInstructorAllTable ||
		table == gradeSummaryByInstructorTermTable ||
		table == gradeSummaryByCourseInstructorTermTable
}

func narrowingError(table string) string {
	if table == gradeSummaryByCourseInstructorTermTable {
		return "groupBy=courseInstructorTerm requires a course filter (courseCodes, prefix, " +
			"or number) or an instructor filter (instructorSlug, instructorId, or instructor)"
	}
	if table == gradeSummaryByInstructorTermTable {
		return "groupBy=instructorTerm requires instructorSlug, instructorId, or instructor"
	}
	return "includeCarried=true requires a course filter (courseCodes, prefix, or number) " +
		"or an instructor filter (instructorSlug, instructorId, or instructor)"
}

// True for the views carrying a `term` column.
func hasTermColumn(table string) bool {
	return table == gradeSummaryByTermTable ||
		table == gradeSummaryByInstructorTermTable ||
		table == gradeSummaryByCourseInstructorTermTable
}

/* ================================= ARGS ================================== */
// For all argument structs, the first character of a field must be upper-case
// so it can be written to when parsing query args.

// Arguments for getting a list of courses.
type CoursesArgs struct {
	// A string of one or multiple comma-separated course codes.
	CourseCodes string `form:"courseCodes"`

	// The course prefix to filter by (ex. CMSC1 for all CMSC1XX courses).
	Prefix string `form:"prefix"`

	// The number to filter by (ex. 132 for CMSC132).
	Number string `form:"number"`

	// A comma-separated list of GenEd codes to filter courses by.
	GenEds string `form:"genEds"`

	// Conditions for credits; for example, eq.3
	Credits []string `form:"credits"`

	// Number of courses to return per page.
	// Default value: 100; Maximum value: 500
	Limit uint16 `form:"limit" binding:"omitempty,min=1,max=500"`

	// The offset of courses to view. For example, offset=30 will return
	// courses starting at the 30th result.
	// Default value: 0
	Offset uint32 `form:"offset"`

	// String of columns to sort by
	SortBy string `form:"sortBy"`
}

func (c *CoursesArgs) setDefaults() {
	if c.Limit == 0 {
		c.Limit = 100
	}
}

// Arguments for getting a list of courses WITH section info.
type CoursesWithSectionsArgs struct {
	// A string of one or multiple comma-separated course codes.
	CourseCodes string `form:"courseCodes"`

	// The course prefix to filter by (ex. CMSC1 for all CMSC1XX courses).
	Prefix string `form:"prefix"`

	// The number to filter by (ex. 132 for CMSC132).
	Number string `form:"number"`

	// A comma-separated list of GenEd codes to filter courses by.
	GenEds string `form:"genEds"`

	// Conditions for credits; for example, eq.3
	Credits []string `form:"credits"`

	// Total class size conditions; for example, lt.30
	TotalClassSize []string `form:"totalClassSize"`

	// Only open sections if true
	OnlyOpen bool `form:"onlyOpen"`

	// Instructor name filter (case sensitive, exact contains match)
	Instructor string `form:"instructor"`

	// Number of courses to return per page.
	// Default value: 100; Maximum value: 500
	Limit uint16 `form:"limit" binding:"omitempty,min=1,max=500"`

	// The offset of courses to view. For example, offset=30 will return
	// courses starting at the 30th result.
	// Default value: 0
	Offset uint32 `form:"offset"`

	// String of columns to sort by
	SortBy string `form:"sortBy"`
}

func (c *CoursesWithSectionsArgs) setDefaults() {
	if c.Limit == 0 {
		c.Limit = 100
	}
}

// Arguments for getting a list of sections.
type SectionsArgs struct {
	// A comma-separated list of course codes to get sections for.
	CourseCodes string `form:"courseCodes"`

	// A prefix to filter courses by. For example, prefix=MATH will return
	// all sections for all MATH courses.
	CoursePrefix string `form:"prefix"`

	// Number of sections to return per page.
	// Default value: 100; Maximum value: 500
	Limit uint16 `form:"limit" binding:"omitempty,min=1,max=500"`

	// The offset of sections to view. For example, offset=30 will return
	// sections starting at the 30th result.
	// Default value: 0
	Offset uint32 `form:"offset"`

	// String of columns to sort by
	SortBy string `form:"sortBy"`

	// Total class size conditions; for example, lt.30
	TotalClassSize []string `form:"totalClassSize"`

	// Only open sections if true
	OnlyOpen bool `form:"onlyOpen"`

	// Instructor name filter (case sensitive, exact contains match)
	Instructor string `form:"instructor"`

	// Instructor slug filter. Prefer this over `instructor`: it matches the
	// resolved instructor rather than a string, so it still finds a professor
	// whose Testudo spelling differs from their canonical record.
	InstructorSlug string `form:"instructorSlug"`
}

func (s *SectionsArgs) setDefaults() {
	if s.Limit == 0 {
		s.Limit = 100
	}
}

// Arguments for the courses an instructor teaches now or taught recently.
type InstructorCoursesArgs struct {
	// The instructor's slug. Required: unfiltered, this is every instructor's
	// courses across three terms, which nothing needs.
	InstructorSlug string `form:"instructorSlug" binding:"required"`
}

// Arguments for getting a list of instructors.
type InstructorArgs struct {
	// A comma-separated list of instructor names.
	InstructorNames string `form:"instructorNames"`

	// A comma-separated list of instructor slugs.
	InstructorSlugs string `form:"instructorSlugs"`

	// Case-insensitive substring match on instructor name.
	//
	// Matched against the normalized name column, so accents and punctuation
	// are ignored on both sides: "obrien" finds "O'Brien" and "jose" finds
	// "José". Without this the only way to find a professor by partial name
	// was to download every instructor and filter client-side, which is what
	// the site did.
	NameSearch string `form:"nameSearch"`

	// Restrict to instructors currently teaching at least one section.
	ActiveOnly bool `form:"activeOnly"`

	// Return the total number of matching rows in the Content-Range header.
	// Costs an extra aggregate over the filtered set, so it is opt-in.
	Count bool `form:"count"`

	// Comma-separated columns to return, instead of the whole row.
	//
	// An instructor row is wide -- eighteen columns, most of them PlanetTerp
	// provenance -- and a caller that wants a rating gets all of it. The course
	// planner needs four of them (`slug`, `name`, `average_rating` and
	// `display_rating`) for all 2,976 active instructors, and the whole row for
	// all of them was 1.3MB.
	//
	// Names are validated against a fixed set rather than forwarded, because
	// this value lands in PostgREST's `select`, where an unchecked string can
	// name columns the endpoint does not intend to publish or embed related
	// tables. An unknown name is rejected rather than dropped: silently
	// returning a column the caller did not ask for is the failure mode this
	// whole file keeps running into.
	Columns string `form:"columns"`

	// Conditions for instructor ratings; for example, gt.3.5
	Ratings []string `form:"ratings"`

	// Number of sections to return per page.
	// Default value: 100; Maximum value: 500
	Limit uint16 `form:"limit" binding:"omitempty,min=1,max=500"`

	// The offset of sections to view. For example, offset=30 will return
	// sections starting at the 30th result.
	// Default value: 0
	Offset uint32 `form:"offset"`

	// String of columns to sort by
	SortBy string `form:"sortBy"`
}

func (i *InstructorArgs) setDefaults() {
	if i.Limit == 0 {
		i.Limit = 100
	}
	// A total order by default, so paging is stable.
	//
	// Postgres promises no particular row order without ORDER BY, and does not
	// repeat the same arbitrary order between queries. Any client paging this
	// endpoint with limit/offset therefore skips some rows and receives others
	// twice: walking `instructors/active` returned all 2,976 rows but only
	// 2,336 distinct professors, and a different ~640 went missing each time.
	//
	// It surfaced as a professor who linked to their page from the professor
	// search but rendered as unlinked plain text in the planner, changing on
	// every reload. The default belongs here rather than in each client,
	// because a caller cannot tell from a correct-looking page that anything
	// was dropped.
	//
	// `slug` because it is unique: the order is total, so no two rows can tie
	// and straddle a page boundary. An explicit sortBy still wins, and callers
	// that pass one are responsible for its stability.
	if i.SortBy == "" {
		i.SortBy = "slug.asc"
	}
}

// Arguments for getting section-level grade distributions.
type GradesArgs struct {
	// A string of one or multiple comma-separated course codes.
	CourseCodes string `form:"courseCodes"`

	// The course prefix to filter by (ex. CMSC1 for all CMSC1XX courses).
	Prefix string `form:"prefix"`

	// The number to filter by (ex. 132 for CMSC132).
	Number string `form:"number"`

	// Conditions for the term code; for example, gte.202008. For a specific
	// set of terms, in.(202408,202501).
	Terms []string `form:"term"`

	// Instructor name filter, in "First Last" order (case sensitive, exact).
	//
	// Deprecated in practice: the same professor is spelled four different
	// ways across the registrar exports, Testudo, and PlanetTerp, so an exact
	// name match silently returns nothing for a large share of instructors.
	// Prefer instructorSlug or instructorId.
	Instructor string `form:"instructor"`

	// Filter by Jupiterp instructor slug. This is the reliable one: it
	// resolves through instructor identity rather than string equality, so it
	// cannot miss because the caller spelled a middle name differently.
	InstructorSlug string `form:"instructorSlug"`

	// Filter by numeric instructor id, for machine clients that already hold
	// one.
	InstructorId uint64 `form:"instructorId"`

	// A comma-separated list of instructor_source values to include. Defaults
	// to every row, except when filtering by instructor; see setDefaults. Use
	// reported,lead to exclude attributions carried across lecture groups.
	InstructorSource string `form:"instructorSource"`

	// Conditions for GPA; for example, gte.3.5
	Gpa []string `form:"gpa"`

	// Conditions for the number of students who received a letter grade; for
	// example, gte.30. Useful for excluding sections too small to read
	// anything into.
	Graded []string `form:"graded"`

	// Number of records to return per page.
	// Default value: 100; Maximum value: 500
	Limit uint16 `form:"limit" binding:"omitempty,min=1,max=500"`

	// The offset of records to view.
	// Default value: 0
	Offset uint32 `form:"offset"`

	// String of columns to sort by
	SortBy string `form:"sortBy"`
}

// The attribution tiers every instructor rollup counts. `course` is left out:
// it carries a name from elsewhere in the course and is sometimes demonstrably
// wrong -- MATH113 Fall 2019 names one instructor on FC05/FC06 and leaves
// FC01-FC04 blank, and `course` hands them all to her.
const defaultInstructorSources = "reported,lead,testudo"

func (g *GradesArgs) setDefaults() {
	if g.Limit == 0 {
		g.Limit = 100
	}
	// Asking "which sections did this professor teach" should answer with the
	// same sections the professor's summary counts. Unfiltered, the `course`
	// tier made a professor's section list larger than their summary, with
	// the extra rows the least reliable ones. A caller who wants them names
	// every tier explicitly.
	if g.InstructorSource == "" &&
		(g.InstructorId != 0 || g.InstructorSlug != "" || g.Instructor != "") {
		g.InstructorSource = defaultInstructorSources
	}
}

// Arguments for getting aggregated grade distributions.
type GradeSummaryArgs struct {
	// How to group the results.
	//
	//   course             one row per course, across every term      (default)
	//   term               one row per course per term
	//   instructor         one row per course per instructor
	//   instructorOverall  one row per instructor, across every course
	//   instructorTerm     one row per instructor per term
	//   courseInstructorTerm  one row per course per instructor per term
	//
	// The last two are what a professor page needs - a headline GPA across
	// everything they have taught, and a trend over time - and neither was
	// expressible before.
	GroupBy string `form:"groupBy" binding:"omitempty,oneof=course term instructor instructorOverall instructorTerm courseInstructorTerm"`

	// When grouping by instructor, also count sections whose instructor was
	// carried from a different lecture group or a differently-coded offering.
	// Wider coverage, lower confidence.
	IncludeCarried bool `form:"includeCarried"`

	// A string of one or multiple comma-separated course codes.
	CourseCodes string `form:"courseCodes"`

	// The course prefix to filter by (ex. CMSC1 for all CMSC1XX courses).
	Prefix string `form:"prefix"`

	// The number to filter by (ex. 132 for CMSC132).
	Number string `form:"number"`

	// Conditions for the term code; only applied when groupBy=term, since the
	// other groupings are aggregated across every term on file.
	Terms []string `form:"term"`

	// Instructor name filter, in "First Last" order (case sensitive, exact).
	// Only applied on the instructor groupings.
	//
	// Deprecated in practice; see the note on GradesArgs.Instructor. Prefer
	// instructorSlug.
	Instructor string `form:"instructor"`

	// Filter by Jupiterp instructor slug. Only applied on the instructor
	// groupings. This is the parameter a professor page should use.
	InstructorSlug string `form:"instructorSlug"`

	// Filter by numeric instructor id. Only applied on the instructor
	// groupings.
	InstructorId uint64 `form:"instructorId"`

	// Conditions for GPA; for example, gte.3.5
	Gpa []string `form:"gpa"`

	// Exclude groups totalling fewer than this many students.
	//
	// Applied to `graded`, not `total`: before Fall 2017 the registrar's total
	// includes students whose outcome was never categorized, so it is not
	// comparable across eras. `graded` is the letter-grade count, which is
	// also the GPA denominator - so this threshold means the same thing as the
	// number the GPA was computed from.
	MinStudents uint16 `form:"minStudents"`

	// Return the total number of matching rows in the Content-Range header.
	Count bool `form:"count"`

	// Number of records to return per page.
	// Default value: 100; Maximum value: 500
	Limit uint16 `form:"limit" binding:"omitempty,min=1,max=500"`

	// The offset of records to view.
	// Default value: 0
	Offset uint32 `form:"offset"`

	// String of columns to sort by
	SortBy string `form:"sortBy"`
}

func (g *GradeSummaryArgs) setDefaults() {
	if g.Limit == 0 {
		g.Limit = 100
	}
	if g.GroupBy == "" {
		g.GroupBy = "course"
	}
}

// Resolve `groupBy` and `includeCarried` to the view that serves them.
func (g GradeSummaryArgs) summaryTable() string {
	switch g.GroupBy {
	case "term":
		return gradeSummaryByTermTable
	case "instructor":
		if g.IncludeCarried {
			return gradeSummaryByInstructorAllTable
		}
		return gradeSummaryByInstructorTable
	case "instructorOverall":
		return gradeSummaryByInstructorOverallTable
	case "instructorTerm":
		return gradeSummaryByInstructorTermTable
	case "courseInstructorTerm":
		return gradeSummaryByCourseInstructorTermTable
	default:
		return gradeSummaryByCourseTable
	}
}

/* =============================== UTILITIES =============================== */

// Reject requests that set more than one of the mutually exclusive course
// filters, all of which target the same column.
func checkCourseFilters(courseCodes, prefix, number string) error {
	set := 0
	for _, arg := range []string{courseCodes, prefix, number} {
		if arg != "" {
			set++
		}
	}
	if set > 1 {
		return errors.New("cannot specify more than one of courseCodes, prefix, and number")
	}
	return nil
}

// Reject requests that set more than one instructor filter. They target the
// same thing by different keys, and the query builder honors them in a fixed
// precedence, so accepting two would mean silently ignoring one of them.
func checkInstructorFilters(name, slug string, id uint64) error {
	set := 0
	if name != "" {
		set++
	}
	if slug != "" {
		set++
	}
	if id != 0 {
		set++
	}
	if set > 1 {
		return errors.New("cannot specify more than one of instructor, instructorSlug, and instructorId")
	}
	return nil
}

// Takes the error from a failed query argument validation/binding and sends a
// message to the caller listing any missing or invalid args.
func sendInvalidArgsError(ctx *gin.Context, argsType reflect.Type, path string, err error) {
	missing := []string{}
	invalid := []string{}

	var valErrs validator.ValidationErrors
	if errors.As(err, &valErrs) {
		errs := err.(validator.ValidationErrors)
		for _, e := range errs {
			fieldName := e.Field()
			if field, ok := argsType.FieldByName(fieldName); ok {
				if e.Tag() == "required" {
					missing = append(missing, field.Tag.Get("form"))
				} else {
					invalid = append(invalid, fmt.Sprintf("%s: %s", fieldName, field.Tag.Get("binding")))
				}
			} else {
				sendInternalError(ctx, path, fmt.Errorf("failed to identify fieldName: %s", fieldName))
				return
			}
		}

		errMsgList := []string{}
		if len(missing) > 0 {
			errMsgList = append(errMsgList, fmt.Sprintf("Missing required fields: %s", strings.Join(missing, ", ")))
		}
		if len(invalid) > 0 {
			errMsgList = append(errMsgList, fmt.Sprintf("Invalid fields: %s", strings.Join(invalid, ", ")))
		}
		errMsg := strings.Join(errMsgList, "; ")
		log.Printf("Received GET %s but was missing arguments: %s", path, errMsg)
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": errMsg,
		})
		return
	}

	// Non-validation bind errors (e.g., strconv.NumError: value out of range)
	log.Printf("Received GET %s with malformed query params: %v", path, err)
	ctx.JSON(http.StatusBadRequest, gin.H{
		"error": "Malformed query parameters. Check types and ranges.",
	})
}

// Takes an internal error and logs it for devs; sends a generic internal error
// message to an API caller. This allows for devs to see internal errors, but
// avoids exposing internal data to callers.
func sendInternalError(ctx *gin.Context, path string, err error) {
	log.Printf("Internal error while handling %s: %s", path, err)
	ctx.JSON(http.StatusInternalServerError, gin.H{
		"error": "Internal server error.",
	})
}

func buildCacheKey(r *http.Request) string {
	base := r.Method + ":" + r.URL.Path
	rawQuery := r.URL.RawQuery
	if rawQuery == "" {
		return base
	}
	parts := strings.Split(rawQuery, "&")
	filtered := parts[:0]
	for _, part := range parts {
		if part == "" {
			continue
		}
		filtered = append(filtered, part)
	}
	if len(filtered) == 0 {
		return base
	}
	sort.Strings(filtered)
	return base + "?" + strings.Join(filtered, "&")
}

// Tell the caller how long this response stays good for.
//
// The service has always known this -- every endpoint passes a TTL to its cache
// -- and has never told anyone. No `Cache-Control`, no `ETag`, nothing. So the
// server would consider instructor data fresh for twelve hours while every
// browser and CDN in front of it refetched the same 1.3MB on each page load.
//
// The TTL is reused rather than invented, because a second set of numbers would
// drift from the first. Note that the two caches stack: a response can sit in
// the service's LRU for up to the TTL and then in a browser for the TTL again,
// so worst-case staleness is twice the value here. That matters most for
// `instructors`, where it delays a newly approved rating; shorten that constant
// if it ever feels long.
//
// Only successful responses are marked cacheable. Caching an error would pin it
// in front of the fix.
func setCacheControl(ctx *gin.Context, status int, ttl time.Duration) {
	if status < 200 || status >= 300 || ttl <= 0 {
		return
	}
	seconds := int(ttl.Seconds())
	ctx.Writer.Header().Set(
		"Cache-Control",
		fmt.Sprintf("public, max-age=%d, stale-while-revalidate=%d", seconds, seconds),
	)
}

func writePayload(ctx *gin.Context, payload *cachedPayload, path string, ttl time.Duration) bool {
	header := ctx.Writer.Header()
	replacedKeys := make(map[string]struct{}, len(payload.header))
	for k := range payload.header {
		replacedKeys[http.CanonicalHeaderKey(k)] = struct{}{}
	}
	for k := range header {
		if _, shouldReplace := replacedKeys[k]; shouldReplace {
			header.Del(k)
		}
	}
	for k, values := range payload.header {
		canonicalKey := http.CanonicalHeaderKey(k)
		header.Del(canonicalKey)
		for _, v := range values {
			header.Add(canonicalKey, v)
		}
	}
	// After the upstream headers are applied, so it cannot be overwritten by a
	// `Cache-Control` copied from PostgREST, and before the body is written,
	// since that is what flushes them.
	setCacheControl(ctx, payload.status, ttl)

	ctx.Status(payload.status)
	if _, err := ctx.Writer.Write(payload.body); err != nil {
		_ = ctx.Error(err)
		log.Printf("Unexpected error occurred while streaming response to caller of %s: %s", path, err)
		return false
	}
	return true
}

func buildPayloadFromResponse(res *http.Response) (*cachedPayload, error) {
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	return &cachedPayload{
		status: res.StatusCode,
		header: filterHeadersForCaching(res.Header),
		body:   body,
	}, nil
}

func (client SupabaseClient) serveFromCache(ctx *gin.Context, path, key string, ttl time.Duration) bool {
	payload, ok := client.cacheFor(path).Get(key)
	if !ok {
		log.Printf("Cache MISS for GET %s with key %s", path, key)
		return false
	}
	if writePayload(ctx, payload, path, ttl) {
		log.Printf("Cache HIT and served GET %s from cache with status %d", path, payload.status)
	}

	return true
}

func (client SupabaseClient) writeAndCacheResponse(ctx *gin.Context, res *http.Response, path, key string, ttl time.Duration) {
	statusText := res.Status
	payload, err := buildPayloadFromResponse(res)
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}
	if writePayload(ctx, payload, path, ttl) {
		log.Printf("Successfully handled GET %s with status %s", path, statusText)
	}
	if res.StatusCode < http.StatusInternalServerError {
		client.cacheFor(path).Set(key, payload, ttl)
	}
}

// General method for getting courses and sending the response to the caller.
func (client SupabaseClient) getCoursesAndSendResponse(
	ctx *gin.Context, columns []string, path string, ttl time.Duration) {
	// Parse args
	var args CoursesArgs
	if err := ctx.ShouldBindQuery(&args); err != nil {
		sendInvalidArgsError(ctx, reflect.TypeOf(args), path, err)
		return
	}
	if args.CourseCodes != "" && args.Prefix != "" && args.Number != "" {
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": "Cannot specify courseCodes, prefix, and number simultaneously",
		})
		return
	}
	if args.CourseCodes != "" && args.Prefix != "" {
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": "Cannot specify both courseCodes and prefix",
		})
		return
	}
	if args.CourseCodes != "" && args.Number != "" {
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": "Cannot specify both courseCodes and number",
		})
		return
	}
	if args.Prefix != "" && args.Number != "" {
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": "Cannot specify both prefix and number",
		})
		return
	}
	args.setDefaults()

	key := buildCacheKey(ctx.Request)
	if client.serveFromCache(ctx, path, key, ttl) {
		return
	}

	// Get data from DB
	res, err := client.getCourses(args, columns)
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	client.writeAndCacheResponse(ctx, res, path, key, ttl)
}

// General method for getting instructors and sending the response to the caller.
func (client SupabaseClient) getInstructorsAndSendResponse(
	ctx *gin.Context, path string, table string, ttl time.Duration) {
	var args InstructorArgs
	if err := ctx.ShouldBindQuery(&args); err != nil {
		sendInvalidArgsError(ctx, reflect.TypeOf(args), path, err)
		return
	}
	if args.InstructorNames != "" && args.InstructorSlugs != "" {
		sendInvalidArgsError(ctx, reflect.TypeOf(args), path, errors.New("cannot specify both instructorNames and instructorSlugs"))
		return
	}
	// Rejected here rather than in the query builder, so a typo answers with
	// the name that was wrong instead of quietly returning every column.
	if args.Columns != "" {
		if _, err := validateInstructorColumns(args.Columns); err != nil {
			sendInvalidArgsError(ctx, reflect.TypeOf(args), path, err)
			return
		}
	}
	args.setDefaults()

	key := buildCacheKey(ctx.Request)
	if client.serveFromCache(ctx, path, key, ttl) {
		return
	}

	// Get data from DB
	res, err := client.getInstructors(args, table)
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	client.writeAndCacheResponse(ctx, res, path, key, ttl)
}

/* =============================== HANDLERS ================================ */

// Docs endpoint
func handleDocs(ctx *gin.Context) {
	ctx.File("docs.html")
}

// Base v0 endpoint
func (client SupabaseClient) handleBaseEndpoint(ctx *gin.Context) {
	ctx.String(http.StatusOK, "Welcome to the Jupiterp API!")
}

// Get a list of courses WITHOUT any section info.
// Example: /v0/courses/?limit=10&offset=50&prefix=CMSC
func (client SupabaseClient) handleGetCourses(ctx *gin.Context) {
	path := "courses"
	client.getCoursesAndSendResponse(ctx, []string{"*"}, path, coursesTTL)
}

// Get a minified list of courses. Returns only the course code and title.
// Same arguments as `handleGetCourses`.
func (client SupabaseClient) handleMinifiedCourses(ctx *gin.Context) {
	path := "courses/minified"
	client.getCoursesAndSendResponse(ctx, []string{"course_code", "name"}, path, coursesTTL)
}

func (client SupabaseClient) handleCoursesWithSections(ctx *gin.Context) {
	path := "courses/withSections"

	var args CoursesWithSectionsArgs
	if err := ctx.ShouldBindQuery(&args); err != nil {
		sendInvalidArgsError(ctx, reflect.TypeOf(args), path, err)
		return
	}
	if (args.CourseCodes != "" && args.Prefix != "" && args.Number != "") ||
		(args.CourseCodes != "" && args.Prefix != "") ||
		(args.CourseCodes != "" && args.Number != "") ||
		(args.Prefix != "" && args.Number != "") {
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": "Cannot specify courseCodes, prefix, and number simultaneously",
		})
		return
	}

	args.setDefaults()

	key := buildCacheKey(ctx.Request)
	if client.serveFromCache(ctx, path, key, sectionsTTL) {
		return
	}

	// Get data from DB
	res, err := client.getCoursesWithSections(args)
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	client.writeAndCacheResponse(ctx, res, path, key, sectionsTTL)
}

// Get a list of sections for a given course.
func (client SupabaseClient) handleGetSections(ctx *gin.Context) {
	path := "sections"

	var args SectionsArgs
	if err := ctx.ShouldBindQuery(&args); err != nil {
		sendInvalidArgsError(ctx, reflect.TypeOf(args), path, err)
		return
	}
	// Both target `course_code`, and the query builder honors only one. Its own
	// message rather than checkCourseFilters', which names a `number` parameter
	// this endpoint does not have.
	if args.CourseCodes != "" && args.CoursePrefix != "" {
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": "cannot specify both courseCodes and prefix",
		})
		return
	}
	args.setDefaults()

	key := buildCacheKey(ctx.Request)
	if client.serveFromCache(ctx, path, key, sectionsTTL) {
		return
	}

	// Get data from DB
	res, err := client.getSections(args)
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	client.writeAndCacheResponse(ctx, res, path, key, sectionsTTL)
}

// Get a list of instructors with their ratings.
func (client SupabaseClient) handleGetInstructors(ctx *gin.Context) {
	path := "instructors"
	client.getInstructorsAndSendResponse(ctx, path, "instructors", instructorsTTL)
}

// Get a list of instructors currently teaching courses.
func (client SupabaseClient) handleGetActiveInstructors(ctx *gin.Context) {
	path := "instructors/active"
	client.getInstructorsAndSendResponse(ctx, path, "active_instructors", instructorsTTL)
}

// Get the courses an instructor teaches in the scraped term or taught in the
// two terms before it.
//
// The scraped term is the one being registered for, not necessarily the one
// in session. From October `/sections` describes the
// coming spring and nothing in it says who is teaching the fall term still in
// session. The review form needs exactly that -- a student reviews the course
// they are sitting in, which has no grade data yet -- so it reads this instead.
// Example: /v1/instructors/courses?instructorSlug=john-pepper
func (client SupabaseClient) handleGetInstructorCourses(ctx *gin.Context) {
	path := "instructors/courses"

	var args InstructorCoursesArgs
	if err := ctx.ShouldBindQuery(&args); err != nil {
		sendInvalidArgsError(ctx, reflect.TypeOf(args), path, err)
		return
	}

	key := buildCacheKey(ctx.Request)
	// The same TTL as sections, which the same scrape rewrites. The backfill
	// writes outside any scrape, so after one a professor's answer can be up
	// to this old here, and as old again in the browser.
	if client.serveFromCache(ctx, path, key, sectionsTTL) {
		return
	}

	res, err := client.getInstructorCourses(args)
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	payload, err := buildPayloadFromResponse(res)
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	// Only a 200 is cached. Until the view's migration is applied and
	// PostgREST's schema cache reloaded, PostgREST answers 404 (PGRST205);
	// caching that would pin every professor's lookup to it for the TTL after
	// the fix landed.
	if payload.status != http.StatusOK {
		log.Printf("GET %s answered %d upstream; not caching", path, payload.status)
		payload.header.Del("Cache-Control")
		ctx.Writer.Header().Set("Cache-Control", "no-store")
		writePayload(ctx, payload, path, 0)
		return
	}

	if writePayload(ctx, payload, path, sectionsTTL) {
		log.Printf("Successfully handled GET %s with status %d", path, payload.status)
	}
	client.cacheFor(path).Set(key, payload, sectionsTTL)
}

// A single course code: a 4-letter department and a 3-digit number with an
// optional letter suffix, as in CMSC330 or ENGL101S.
var courseCodePattern = regexp.MustCompile(`^[A-Z]{4}[0-9]{3}[A-Z]{0,2}$`)

// Arguments for the endpoints that describe one course.
type CourseDetailArgs struct {
	// The course. Required: these views are only ever read a course at a time,
	// and unfiltered they are every instructor of every course.
	CourseCode string `form:"courseCode" binding:"required"`
}

// Serve every row of `table` for one course, in `order`.
//
// Shared by the course-page endpoints, which differ only in the view they read.
func (client SupabaseClient) serveCourseDetail(ctx *gin.Context, path, table, order string, ttl time.Duration) {
	var args CourseDetailArgs
	if err := ctx.ShouldBindQuery(&args); err != nil {
		sendInvalidArgsError(ctx, reflect.TypeOf(args), path, err)
		return
	}
	course := strings.ToUpper(strings.TrimSpace(args.CourseCode))
	if !courseCodePattern.MatchString(course) {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "courseCode must look like CMSC330"})
		return
	}

	key := buildCacheKey(ctx.Request)
	if client.serveFromCache(ctx, path, key, ttl) {
		return
	}

	params := url.Values{}
	params.Set("select", "*")
	params.Set("course_code", "eq."+course)
	params.Set("order", order)
	res, err := client.request(table, params.Encode())
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	payload, err := buildPayloadFromResponse(res)
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	// Only a 200 is cached, for the reason given in handleGetInstructorCourses:
	// until the view's migration is applied PostgREST answers 404, and caching
	// that would outlive the fix.
	if payload.status != http.StatusOK {
		log.Printf("GET %s answered %d upstream; not caching", path, payload.status)
		payload.header.Del("Cache-Control")
		ctx.Writer.Header().Set("Cache-Control", "no-store")
		writePayload(ctx, payload, path, 0)
		return
	}

	if writePayload(ctx, payload, path, ttl) {
		log.Printf("Successfully handled GET %s with status %d", path, payload.status)
	}
	client.cacheFor(path).Set(key, payload, ttl)
}

// Get who taught a course, term by term, newest term first.
//
// Covers every term with grade data, plus the scraped term and the one before
// it. Rows from a term with grades carry that instructor's GPA in the course
// that term; the two newest terms have none yet.
// Example: /v1/courses/instructors?courseCode=CMSC330
func (client SupabaseClient) handleGetCourseInstructors(ctx *gin.Context) {
	// The newest two terms come from the same scrape that rewrites sections.
	client.serveCourseDetail(ctx, "courses/instructors", "course_term_instructors",
		"term.desc,instructor", sectionsTTL)
}

// Get how each instructor of a course is rated in that course.
//
// One row per instructor with at least one review naming the course.
// Example: /v1/courses/ratings?courseCode=CMSC330
func (client SupabaseClient) handleGetCourseRatings(ctx *gin.Context) {
	// As short as the reviews list: this is an aggregate of the same rows, and
	// a page showing a new review beside a count that excludes it reads as a bug.
	client.serveCourseDetail(ctx, "courses/ratings", "course_instructor_ratings",
		"review_count.desc,instructor", reviewsTTL)
}

// Get one course's details, whether or not it is offered in the current term.
//
// `/v1/courses` reads the scraped term's snapshot, which drops a course the
// term it stops being offered. This reads `course_details`, which keeps the
// last details scraped for every course along with the term they are from.
// Example: /v1/courses/details?courseCode=PHIL370
func (client SupabaseClient) handleGetCourseDetails(ctx *gin.Context) {
	client.serveCourseDetail(ctx, "courses/details", "course_details", "course_code", coursesTTL)
}

// Get a list of all 4-letter department codes.
func (client SupabaseClient) handleGetDepartments(ctx *gin.Context) {
	path := "deptList"

	key := buildCacheKey(ctx.Request)
	if client.serveFromCache(ctx, path, key, departmentsTTL) {
		return
	}

	// Get data from DB
	res, err := client.getDepartments()
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	payload, err := buildPayloadFromResponse(res)
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	// There are always departments, so an empty list means the request landed
	// between the scraper's delete and insert. Serve it, but never cache it --
	// here or in the browser -- or course search stays broken until it expires.
	if payload.status == http.StatusOK && bytes.Equal(bytes.TrimSpace(payload.body), []byte("[]")) {
		log.Printf("GET %s returned no departments; not caching", path)
		payload.header.Del("Cache-Control")
		ctx.Writer.Header().Set("Cache-Control", "no-store")
		writePayload(ctx, payload, path, 0)
		return
	}

	if writePayload(ctx, payload, path, departmentsTTL) {
		log.Printf("Successfully handled GET %s with status %d", path, payload.status)
	}
	if payload.status < http.StatusInternalServerError {
		client.cacheFor(path).Set(key, payload, departmentsTTL)
	}
}

// Get section-level grade distributions.
// Example: /v0/grades?courseCodes=CMSC132&term=gte.202008&sortBy=term.desc
func (client SupabaseClient) handleGetGrades(ctx *gin.Context) {
	path := "grades"

	var args GradesArgs
	if err := ctx.ShouldBindQuery(&args); err != nil {
		sendInvalidArgsError(ctx, reflect.TypeOf(args), path, err)
		return
	}
	if err := checkCourseFilters(args.CourseCodes, args.Prefix, args.Number); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := checkInstructorFilters(args.Instructor, args.InstructorSlug, args.InstructorId); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	args.setDefaults()

	key := buildCacheKey(ctx.Request)
	if client.serveFromCache(ctx, path, key, gradesTTL) {
		return
	}

	// Get data from DB
	res, err := client.getGrades(args)
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	client.writeAndCacheResponse(ctx, res, path, key, gradesTTL)
}

// Get grade distributions aggregated by course, by course and term, by course
// and instructor, by instructor overall, or by instructor and term.
// Example: /v0/grades/summary?groupBy=instructor&courseCodes=CMSC330&minStudents=100
// Example: /v0/grades/summary?groupBy=instructorOverall&instructorSlug=shane-walsh
func (client SupabaseClient) handleGetGradeSummary(ctx *gin.Context) {
	path := "grades/summary"

	var args GradeSummaryArgs
	if err := ctx.ShouldBindQuery(&args); err != nil {
		sendInvalidArgsError(ctx, reflect.TypeOf(args), path, err)
		return
	}
	if err := checkCourseFilters(args.CourseCodes, args.Prefix, args.Number); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// `getGradeSummary` honors instructorId, then instructorSlug, then
	// instructor, in that fixed order -- so two of them means one is dropped.
	// `/grades` has always rejected that; this endpoint accepted it and
	// answered with rows the caller did not ask for.
	if err := checkInstructorFilters(args.Instructor, args.InstructorSlug, args.InstructorId); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	args.setDefaults()

	table := args.summaryTable()

	// Reject filters the chosen grouping cannot honor, rather than dropping
	// them. A caller who asks for one professor's CMSC132 numbers and silently
	// receives their average across every course they have ever taught has no
	// way to notice.
	if isCourselessSummary(table) &&
		(args.CourseCodes != "" || args.Prefix != "" || args.Number != "") {
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": "groupBy=" + args.GroupBy + " aggregates across every course, " +
				"so courseCodes, prefix, and number do not apply; use groupBy=instructor " +
				"for per-course figures",
		})
		return
	}
	if !isInstructorSummary(table) &&
		(args.InstructorSlug != "" || args.InstructorId != 0 || args.Instructor != "") {
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": "instructor filters require groupBy=instructor, instructorOverall, " +
				"or instructorTerm",
		})
		return
	}
	if !hasTermColumn(table) && len(args.Terms) > 0 {
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": "groupBy=" + args.GroupBy + " aggregates across every term, " +
				"so term does not apply; use groupBy=term or groupBy=instructorTerm",
		})
		return
	}
	// Two groupings are plain views rather than materialized ones, and
	// unnarrowed each is a full aggregate over every grade row -- the shape
	// that took `grade_terms` past the anon role's 3s statement timeout. They
	// stay plain because they are only useful narrowed: one professor's trend,
	// or one course's widened per-professor breakdown. So a narrowing filter is
	// required rather than hoped for.
	if needsNarrowing(table) &&
		args.CourseCodes == "" && args.Prefix == "" && args.Number == "" &&
		args.InstructorSlug == "" && args.InstructorId == 0 && args.Instructor == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{
			"error": narrowingError(table),
		})
		return
	}

	key := buildCacheKey(ctx.Request)
	if client.serveFromCache(ctx, path, key, gradesTTL) {
		return
	}

	// Get data from DB
	res, err := client.getGradeSummary(args, table)
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	client.writeAndCacheResponse(ctx, res, path, key, gradesTTL)
}

// Get every term for which grade data is available.
func (client SupabaseClient) handleGetGradeTerms(ctx *gin.Context) {
	path := "grades/terms"

	key := buildCacheKey(ctx.Request)
	if client.serveFromCache(ctx, path, key, gradesTTL) {
		return
	}

	// Get data from DB
	res, err := client.getGradeTerms()
	if err != nil {
		sendInternalError(ctx, path, err)
		return
	}

	client.writeAndCacheResponse(ctx, res, path, key, gradesTTL)
}
