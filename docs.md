# Jupiterp API Docs (pre-release)

## Introduction

Welcome to the Jupiterp API, a free and open-source API to get detailed course data for the University of Maryland. Currently, the API is in pre-release phase and is unstable; expect breaking changes, but the information in these docs should be correct and up-to-date.

For any questions or bugs, please contact [admin@jupiterp.com](mailto:admin@jupiterp.com).

Feel free to view or contribute to the project [on GitHub](https://www.github.com/jupiterp-umd/api).

## Versions

Everything is served under **`/v1`**. Use it for new work.

**`/v0` still works and is not going away.** Every read endpoint documented here
answers on both prefixes, from the same handlers, returning the same bytes —
`/v0/courses` and `/v1/courses` are the same endpoint. Existing clients,
including [`@jupiterp/jupiterp`](https://www.npmjs.com/package/@jupiterp/jupiterp)
1.x, need no change and there is no migration deadline.

The two prefixes are held together by a parity check that compares every read
endpoint across both, so they cannot quietly drift apart.

## Endpoints

| path | description | link |
| :-- | :-- | :-- |
| `/v1/` | Base endpoint | [jump](#-v1-) |
| `/v1/courses` | Get a list of courses with full course info | [jump](#-v1-courses-) |
| `/v1/courses/minified` | Get a list of courses with just the code and title for each | [jump](#-v1-courses-minified-) |
| `/v1/courses/withSections` | Get a list of courses, including section data for each course | [jump](#-v1-courses-withsections-) |
| `/v1/courses/instructors` | Get who taught one course, term by term | [jump](#-v1-courses-instructors-) |
| `/v1/courses/ratings` | Get how each instructor of one course is rated in that course | [jump](#-v1-courses-ratings-) |
| `/v1/courses/details` | Get one course's details, whether or not it is offered this term | [jump](#-v1-courses-details-) |
| `/v1/sections` | Get a list of sections for courses | [jump](#-v1-sections-) |
| `/v1/instructors` | Get a list of instructors and their ratings | [jump](#-v1-instructors-) |
| `/v1/instructors/active` | Get a list of instructors actively teaching a course | [jump](#-v1-instructors-active-) |
| `/v1/instructors/courses` | Get the courses one instructor teaches in the scraped term or taught in the two terms before it | [jump](#-v1-instructors-courses-) |
| `/v1/deptList` | Get a list of 4-letter department codes | [jump](#-v1-deptlist-) |
| `/v1/grades` | Get grade distributions for individual sections | [jump](#-v1-grades-) |
| `/v1/grades/summary` | Get grade distributions aggregated by course, term, or instructor | [jump](#-v1-grades-summary-) |
| `/v1/grades/terms` | Get the terms for which grade data is available | [jump](#-v1-grades-terms-) |

### `/v1/` 

[(back to endpoints)](#endpoints)

This is the base endpoint for the Jupiterp API. It will simply return a HTTP StatusOK with some text to indicate that the Jupiterp API is online.

### `/v1/courses` 

[(back to endpoints)](#endpoints)

Gets a list of courses that match the given query parameters. This endpoint does not return section information; for section info, use the `sections` endpoint listed below.

#### Query parameters

| param | description | example |
|:--|:--|:--|
| `courseCodes` (optional) | A string of one or multiple comma-separated course codes to fetch course data for; cannot set both `courseCodes` and `prefix`. | `courseCodes=CMSC132,MATH141` |
| `prefix` (optional) | The course prefix to match records to; for instance, `CMSC1` would match all CMSC1XX courses (like CMSC131 and CMSC132); cannot set both `courseCodes` and `prefix`. | `prefix=CMSC1` |
| `number` (optional) | The course number to search for across multiple departments; for instance, `433` would match to courses like AOSC433, AREC433, etc. | `number=433` |
| `genEds` (optional) | A string of one or multiple comma-separated Gen-Eds to filter for; if multiple Gen-Eds are included, the API will return courses that satisfy all listed Gen-Eds. | `genEds=DVUP,DSSP` |
| `credits` (optional) | A string of equalities/inequalities to filter courses by how many credits they have. For courses with a range of possible credit values, filters by the minimum number of credits. Possible equality/inequality expressions are: `eq`, `lte`, `lt`, `gt`, `gte`, `neq` (for equal to, less than or equal to, less than, etc.). For multiple conditions, use multiple `credits` arguments. | `credits=gt.1&credits=lt.5` |
|`limit` (optional) | Maximum number of course records to return; defaults to 100, maximum of 500. | `limit=10` |
| `offset` (optional) | How many records to skip when returning courses; defaults to 0 | `offset=10` |
| `sortBy` (optional) | A comma-separated list of which columns to sort by when returning; can be sorted in ascending (`.asc`) or descending (`.desc`) order. | `sortBy=name.asc,min_credits.desc` |

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `course_code` | string | The unique course code for a course, which consists of a four-letter department code, a three digit course identifier, and optional letters at the end. |
| `name` | string | The name of a course, providing very brief information about the subject of the course. |
| `min_credits` | int | The minimum number of credits this course is worth. For courses that do not have a range of possible credit values, this field is simply the number of credits the course is worth. All courses have a non-null `min_credits` field. |
| `max_credits` | int or null | The maximum number of credits a course is worth, if the course has a range of possible credit values. For courses that have a set credit value, this field will be null. |
| `gen_eds` | string[] or null | A list of four-letter codes for the Gen-Ed requirements this course satisfies (ex. DSSP, DVUP). |
| `conditions` | string[] or null | A list of additionall conditions listed for this course. This consists of things like prerequisites, corequisites, or additional information. |
| `description` | string or null | A detailed description of the course. Some courses do not have a description, especially independent research courses. |

#### Examples

##### Getting multiple specific courses

Request: `GET http://api.jupiterp.com/v1/courses?courseCodes=CMSC131,MATH141`

Response:
```
[
  {
    "course_code": "CMSC131",
    "name": "Object-Oriented Programming I",
    "min_credits": 4,
    "max_credits": null,
    "gen_eds": null,
    "conditions": [
      "Corequisite: MATH140. ",
      "Credit only granted for: CMSC131, CMSC133 or CMSC141."
    ],
    "description": "Introduction to programming and computer science.
    Emphasizes understanding and implementation of applications using
    object-oriented techniques. Develops skills such as program design and
    testing as well as implementation of programs using a graphical IDE.
    Programming done in Java."
  },
  {
    "course_code": "MATH141",
    "name": "Calculus II",
    "min_credits": 4,
    "max_credits": null,
    "gen_eds": null,
    "conditions": [
      "Prerequisite: Minimum grade of C- in MATH140."
    ],
    "description": "Continuation of MATH140, including techniques of
    integration, improper integrals, applications of integration (such as
    volumes, work, arc length, moments), inverse functions, exponential and
    logarithmic functions, sequences and series."
  }
]
```

##### Getting courses that satisfy Gen-Ed requirements

Request: `GET http://api.jupiterp.com/v1/courses?genEds=DVUP,DSSP&limit=2&sortBy=courseCode.asc`

Response:
```
[
  {
    "course_code": "AAST351",
    "name": "Asian Americans and Media",
    "min_credits": 3,
    "max_credits": null,
    "gen_eds": [
      "DSSP",
      "DVUP"
    ],
    "conditions": [
      "Credit only granted for: AAST351, AAST398M or AAST398N. ",
      "Formerly: AAST398M, AAST398N."
    ],
    "description": "From yellow peril invaders to model minority allies, Asian 
    Americans have crafted their own dynamic cultural expressions in a number 
    of media from film, television, and music to fashion, sports, and food that
    reveal and contest the contradictions of the U.S. nation-state. Asian
    American culture also uniquely sits at the nexus of immigration flows and
    digital technologies, providing a transnational lens to view the US place
    in the world. This advanced course, then, will introduce students to the
    study and practice of Asian American culture as multiple , hybrid, and
    heterogeneous. It will do so through three sections: section one will
    introduce students to classical, cultural, and media concepts as well as
    relevant keywords outlined by Asian American Studies scholars; section two
    will review the work of Asian American cultural theorists; section three
    will focus on analyses of particular Asian American cultural productions.
    In doing so, students will gain an understanding of the shifting and
    interlocking tensions among the local, the national, and the global that
    form the cultural geographies of Asian America."
  },
  {
    "course_code": "AMST320",
    "name": "(Dis)ability in American Film",
    "min_credits": 3,
    "max_credits": null,
    "gen_eds": [
      "DSHU",
      "DSSP",
      "DVUP"
    ],
    "conditions": [
      "Credit only granted for: AMST320 or AMST328X. ",
      "Formerly: AMST328X."
    ],
    "description": "Explores the connection between film and disability
    through an analysis of independent and mainstream American films in various
    film genres. Specifically, we will consider how these film representations
    reflect and/or challenge the shifting social perspectives of disability
    over the 20th and 21st centuries.  Beginning with the presentation of
    disability as theatrical spectacle in the traveling sideshow and early
    cinema, we will work our way through film history to develop an
    understanding of our society's complicated relationship with disability."
  }
]
```

### `/v1/courses/minified` 

[(back to endpoints)](#endpoints)

Gets a minified list of courses that satisfy the given parameters. Takes the same parameters as the `/v1/courses` endpoint, but returns only the course code and title.

#### Query parameters

Same as the parameters for `/v1/courses`; see [here](#-v1-courses-).

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `course_code` | string | The unique course code for a course, which consists of a four-letter department code, a three digit course identifier, and optional letters at the end. |
| `name` | string | The name of a course, providing very brief information about the subject of the course. |

#### Examples

##### Getting courses with a specific prefix

Request: `GET http://api.jupiterp.com/v1/courses/minified?prefix=ASTR4&sortBy=name.asc`

Response:
```
[
  {
    "course_code": "ASTR422",
    "name": "Cosmology"
  },
  {
    "course_code": "ASTR421",
    "name": "Galaxies"
  },
  {
    "course_code": "ASTR498",
    "name": "Special Problems in Astronomy"
  }
]
```

### `/v1/courses/withSections` 

[(back to endpoints)](#endpoints)

Gets a list of full courses data and associated sections data. Each returned course also contains a (potentially-empty) list of sections for that course.

#### Query parameters

| param | description | example |
|:--|:--|:--|
| `courseCodes` (optional) | A string of one or multiple comma-separated course codes to fetch course data for; cannot set both `courseCodes` and `prefix`. | `courseCodes=CMSC132,MATH141` |
| `prefix` (optional) | The course prefix to match records to; for instance, `CMSC1` would match all CMSC1XX courses (like CMSC131 and CMSC132); cannot set both `courseCodes` and `prefix`. | `prefix=CMSC1` |
| `number` (optional) | The course number to search for across multiple departments; for instance, `433` would match to courses like AOSC433, AREC433, etc. | `number=433` |
| `genEds` (optional) | A string of one or multiple comma-separated Gen-Eds to filter for; if multiple Gen-Eds are included, the API will return courses that satisfy all listed Gen-Eds. | `genEds=DVUP,DSSP` |
| `credits` (optional) | A string of equalities/inequalities to filter courses by how many credits they have. For courses with a range of possible credit values, filters by the minimum number of credits. Possible equality/inequality expressions are: `eq`, `lte`, `lt`, `gt`, `gte`, `neq` (for equal to, less than or equal to, less than, etc.). For multiple conditions, use multiple `credits` arguments. | `credits=gt.1&credits=lt.5` |
| `totalClassSize` (optional) | A string of equalities/inequalities to filter by the total number of seats in a section. Possible expressions are: `eq`, `lte`, `lt`, `gt`, `gte`, `neq` (for equal to, less than or equal to, less than, etc.). For multiple conditions, use multiple `totalClassSize` arguments. | `totalClassSize=gt.40&totalClassSize=le.50` |
| `onlyOpen` (optional) | If set to true, only returns sections with more than zero open seats. | `onlyOpen=true` |
| `instructor` (optional) | Return only sections that have the given instructor in the `instructors` field. This field is case-sensitive. | `instructor=Darryll%20Pines` |
|`limit` (optional) | Maximum number of course records to return; defaults to 100, maximum of 500. | `limit=10` |
| `offset` (optional) | How many records to skip when returning courses; defaults to 0 | `offset=10` |
| `sortBy` (optional) | A comma-separated list of which columns to sort by when returning; can be sorted in ascending (`.asc`) or descending (`.desc`) order. | `sortBy=name.asc,min_credits.desc` |

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `course_code` | string | The unique course code for a course, which consists of a four-letter department code, a three digit course identifier, and optional letters at the end. |
| `name` | string | The name of a course, providing very brief information about the subject of the course. |
| `min_credits` | int | The minimum number of credits this course is worth. For courses that do not have a range of possible credit values, this field is simply the number of credits the course is worth. All courses have a non-null `min_credits` field. |
| `max_credits` | int or null | The maximum number of credits a course is worth, if the course has a range of possible credit values. For courses that have a set credit value, this field will be null. |
| `gen_eds` | string[] or null | A list of four-letter codes for the Gen-Ed requirements this course satisfies (ex. DSSP, DVUP). |
| `conditions` | string[] or null | A list of additionall conditions listed for this course. This consists of things like prerequisites, corequisites, or additional information. |
| `description` | string or null | A detailed description of the course. Some courses do not have a description, especially independent research courses. |
| `sections` | Section[] | A list of `Section`s. A `Section` consists of the fields described in the output of `/v1/sections` (see [here](#-v1-sections-)) |

#### Examples

##### Getting a course with sections data

Request: `GET http://api.jupiterp.com/v1/courses/withSections?courseCodes=CMSC433`

Response:
```
[
  {
    "course_code": "CMSC433",
    "name": "Programming Language Technologies and Paradigms",
    "min_credits": 3,
    "max_credits": null,
    "gen_eds": null,
    "conditions": [
      "Prerequisite: Minimum grade of C- in CMSC330; or must be in the
      (Computer Science (Doctoral), Computer Science (Master's)) program. ",
      "Restriction: Permission of CMNS-Computer Science department."
    ],
    "description": "Programming language technologies (e.g., object-oriented
    programming), their implementations and use in software design and
    implementation.",
    "sections": [
      {
        "holdfile": 0,
        "meetings": [
          "TuTh-11:00am-12:15pm-CSI-1115"
        ],
        "sec_code": "0101",
        "waitlist": 3,
        "open_seats": 0,
        "course_code": "CMSC433",
        "instructors": [
          "Anwar Mamat"
        ],
        "total_seats": 140
      },
      {
        "holdfile": null,
        "meetings": [
          "TuTh-3:30pm-4:45pm-IRB-0318"
        ],
        "sec_code": "0201",
        "waitlist": 0,
        "open_seats": 7,
        "course_code": "CMSC433",
        "instructors": [
          "Anwar Mamat"
        ],
        "total_seats": 50
      }
    ]
  }
]
```

### `/v1/sections` 

[(back to endpoints)](#endpoints)

Get sections for specific courses, or for all courses that match a course code prefix. Note that some courses don't have any sections; for example, most independent research courses, like ASTR498, will not return any sections.

#### Query parameters

| param | description | example |
|:--|:--|:--|
| `courseCodes` (optional) | A string of one or multiple comma-separated course codes to fetch course data for; cannot set both `courseCodes` and `prefix`. | `courseCodes=CMSC132,MATH141` |
| `prefix` (optional) | The course prefix to match records to; for instance, `CMSC1` would match all CMSC1XX courses (like CMSC131 and CMSC132); cannot set both `courseCodes` and `prefix`. | `prefix=CMSC1` |
| `totalClassSize` (optional) | A string of equalities/inequalities to filter by the total number of seats in a section. Possible expressions are: `eq`, `lte`, `lt`, `gt`, `gte`, `neq` (for equal to, less than or equal to, less than, etc.). For multiple conditions, use multiple `totalClassSize` arguments. | `totalClassSize=gt.40&totalClassSize=le.50` |
| `onlyOpen` (optional) | If set to true, only returns sections with more than zero open seats. | `onlyOpen=true` |
| `instructor` (optional) | Return only sections that have the given instructor in the `instructors` field. This field is case-sensitive. | `instructor=Darryll%20Pines` |
|`limit` (optional) | Maximum number of course records to return; defaults to 100, maximum of 500. | `limit=10` |
| `offset` (optional) | How many records to skip when returning courses; defaults to 0 | `offset=10` |
| `sortBy` (optional) | A comma-separated list of which columns to sort by when returning; can be sorted in ascending (`.asc`) or descending (`.desc`) order. | `sortBy=name.asc,min_credits.desc` |

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `course_code` | string | The unique course code for a course, which consists of a four-letter department code, a three digit course identifier, and optional letters at the end. |
| `sec_code` | string | The code (usually 4 numbers, but sometimes includes letters) for a section. The `sec_code` is unique within a given course, but a section may have the same `sec_code` as a section with a different `course_code`. |
| `instructors` | string[] | A list of the names of instructors teaching a course. Instructor may not be an actual name; for instance, it could be "Instructor: TBA". |
| `meetings` | string[] | A list of meeting times and places for the section. Meeting strings have different formats depending on the class format: <ul><li>In-person, synchronous: "Days-StartTime-EndTime-Building-Room"</li><li>Online, synchronous: "Days-StartTime-EndTime-OnlineSync"</li><li>Online, asynchronous: "OnlineAsync"</li><li>Unspecified: "Unspecified"</li></ul> Some courses can have both synchronous and asynchronous meetings. |
|`open_seats` | int | The number of available seats for this section. |
| `total_seats` | int | The total number of seats in this section. |
| `waitlist` | int | How many people are on the waitlist for this section. |
| `holdfile` | int or null | The number of people on the holdfile for this section, if a holdfile exists. |

#### Examples

##### Getting all sections for a course

Request: `GET http://api.jupiterp.com/v1/sections?courseCodes=CMSC433`

Response:
```
[
  {
    "course_code": "CMSC433",
    "sec_code": "0101",
    "instructors": [
      "Anwar Mamat"
    ],
    "meetings": [
      "TuTh-11:00am-12:15pm-CSI-1115"
    ],
    "open_seats": 0,
    "total_seats": 140,
    "waitlist": 7,
    "holdfile": 0
  },
  {
    "course_code": "CMSC433",
    "sec_code": "0201",
    "instructors": [
      "Anwar Mamat"
    ],
    "meetings": [
      "TuTh-3:30pm-4:45pm-IRB-0318"
    ],
    "open_seats": 15,
    "total_seats": 50,
    "waitlist": 0,
    "holdfile": null
  }
]
```

### `/v1/instructors` 

[(back to endpoints)](#endpoints)

Get a list of all instructors and their average ratings, including instructors not actively teaching any courses.

#### Query parameters

| param | description | example |
|:--|:--|:--|
| `instructorNames` (optional) | A comma-separated list of instructor names to get results for. Cannot set both `instructorNames` and `instructorSlugs`. | `instructorNames=Testudo%20Terrapin,Darryll%20Pines` |
| `instructorSlugs` (optional) | A comma-separated list of instructor slugs to get results for; slugs are the internal identifier used to distinguish an instructor and are unique to each instructor. Cannot set both `instructorNames` and `instructorSlugs`. | `instructorSlugs=shane-walsh,darryll-pines` |
| `nameSearch` (optional) | Case-insensitive substring match on instructor name. Matched against a normalized form of the name, so accents and punctuation are ignored on both sides: `obrien` matches "O'Brien" and `jose` matches "José". | `nameSearch=walsh` |
| `activeOnly` (optional) | If true, only returns instructors currently teaching at least one section. | `activeOnly=true` |
| `count` (optional) | If true, the total number of matching records is returned in the `Content-Range` response header (`0-49/4812`). Costs an extra aggregate over the filtered set, so it is off by default. | `count=true` |
| `columns` (optional) | A comma-separated list of fields to return instead of the whole row. Allowed: `slug`, `name`, `average_rating`, `id`, `name_norm`, `pt_slug`, `pt_average_rating`, `pt_review_count`, `pt_snapshot_at`, `jupiterp_rating`, `jupiterp_review_count`, `display_rating`, `combined_rating`, `first_seen_term`, `last_seen_term`, `is_active`, `created_at`, `updated_at`. Any other name is rejected with a 400. | `columns=slug,name,display_rating` |
| `ratings` (optional) | A string of equalities/inequalities to filter instructors by `average_rating`, the ranking score (the same value as `combined_rating`), not `display_rating`. Possible equality/inequality expressions are: eq, lte, lt, gt, gte, neq (for equal to, less than or equal to, less than, etc.). For multiple conditions, use multiple ratings arguments. | `ratings=gt.3.14&ratings=lt.5` |
| `limit` (optional) | The number of results to return. Defaults to 100, maximum of 500. | `limit=10`|
|`offset` (optional) | How many records to skip when returning results; defaults to 0 | `offset=5` |
| `sortBy` (optional) | A comma-separated list of which columns to sort by when returning; can be sorted in ascending (`.asc`) or descending (`.desc`) order. | `sortBy=average_rating.asc,name.desc` |

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `slug` | string | The internal string used to identify an individual instructor, unique to that instructor. See PlanetTerp API spec for more info. |
| `name` | string | The instructor's name as listed on PlanetTerp |
| `average_rating` | float | Legacy alias of `combined_rating`, kept for v0 clients. |
| `display_rating` | float | The rating to show a reader: the recency-weighted average of Jupiterp reviews and the PlanetTerp baseline. Null when no reviews count toward it: no approved Jupiterp reviews, and no PlanetTerp reviews recent enough to count. |
| `combined_rating` | float | The rating to rank by: `display_rating` pulled toward the site-wide average by a fixed number of notional reviews, so a professor with one 5-star review does not outrank one with sixty 4.8s. Not an average of the professor's reviews. |

#### Examples

##### Getting high-rated, non-5 star instructors

Request: `GET http://api.jupiterp.com/v1/instructors?ratings=gt.4.5&ratings=lt.5&limit=5&sortBy=average_rating.desc,name.desc`

Response:
```
[
  {
    "slug": "gramlich_meredith",
    "name": "Meredith Gramlich",
    "average_rating": 4.9667
  },
  {
    "slug": "cropper",
    "name": "Maureen Cropper",
    "average_rating": 4.9474
  },
  {
    "slug": "gruber_sean",
    "name": "Sean Gruber",
    "average_rating": 4.9398
  },
  {
    "slug": "o’brien",
    "name": "Terrence O’Brien",
    "average_rating": 4.9375
  },
  {
    "slug": "zomback",
    "name": "Jenna Zomback",
    "average_rating": 4.9355
  }
]
```

### `/v1/instructors/active`

[(back to endpoints)](#endpoints)

Get all instructors that are currently teaching a course, as listed on Testudo.

#### Query Parameters

Same as `/v1/instructors`; see [here](#-v1-instructors-).

#### Output

Same as `/v1/instructors`; see [here](#-v1-instructors-).

#### Examples

##### Getting instructors currently teaching a course

Request: `GET http://api.jupiterp.com/v1/instructors/active?limit=5`

Response:
```
[
  {
    "slug": "abadi_daniel",
    "name": "Daniel Abadi",
    "average_rating": 3.122
  },
  {
    "slug": "abasi",
    "name": "Ali Abasi",
    "average_rating": null
  },
  {
    "slug": "abbasi",
    "name": "Hossein Abbasi",
    "average_rating": 3.7791
  },
  {
    "slug": "abdul-alim",
    "name": "Jamaal Abdul-Alim",
    "average_rating": 3.25
  },
  {
    "slug": "abioye",
    "name": "Victor Abioye",
    "average_rating": null
  }
]
```

### `/v1/courses/instructors`

[(back to endpoints)](#endpoints)

Get who taught one course, term by term.

Covers every term with grade data, plus the term currently scraped from Testudo and the one before it. Those two newest terms have no grades yet, so their rows carry no numbers.

#### Query Parameters

| parameter | type | description | example |
| :-- | :--: | :-- | :-- |
| `courseCode` | string | **Required.** One course code. | `CMSC330` |

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `course_code` | string | The course code. |
| `term` | int | Six-digit term code. |
| `instructor_id` | int | The instructor's id. |
| `instructor_slug` | string | The instructor's slug. |
| `instructor` | string | The instructor's name. |
| `section_count` | int \| null | Sections of the course this instructor taught that term. `null` for a term without grade data. |
| `graded` | int \| null | Students given a letter grade in those sections. `null` for a term without grade data. |
| `gpa` | float \| null | This instructor's average GPA in the course that term. `null` without grade data. |

Newest term first, then by instructor name. An unknown course returns `[]`.

#### Example

Request: `GET http://api.jupiterp.com/v1/courses/instructors?courseCode=CMSC330`

Response:
```
[
  {
    "course_code": "CMSC330",
    "term": 202601,
    "instructor_id": 4211,
    "instructor_slug": "anwar-mamat",
    "instructor": "Anwar Mamat",
    "section_count": 7,
    "graded": 229,
    "gpa": 3.033
  }
]
```

### `/v1/courses/ratings`

[(back to endpoints)](#endpoints)

Get how each instructor of one course is rated in that course.

One row per instructor with at least one published review naming the course. `rating` is the plain average of those reviews, from Jupiterp and PlanetTerp together; it is not recency-weighted the way an instructor's overall `display_rating` is.

#### Query Parameters

| parameter | type | description | example |
| :-- | :--: | :-- | :-- |
| `courseCode` | string | **Required.** One course code. | `CMSC330` |

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `course_code` | string | The course code. |
| `instructor_id` | int | The instructor's id. |
| `instructor_slug` | string | The instructor's slug. |
| `instructor` | string | The instructor's name. |
| `rating` | float | Average of this instructor's reviews for this course. |
| `review_count` | int | How many reviews that is. |
| `jupiterp_review_count` | int | How many of them were submitted on Jupiterp. |
| `last_review_at` | string | When the newest of them was written. |
| `overall_rating` | float \| null | The instructor's `display_rating` across all courses. |
| `overall_review_count` | int | The instructor's review count across all courses. |
| `is_active` | bool | Whether the instructor is teaching in the scraped term. |

Most-reviewed first. An unknown course returns `[]`.

#### Example

Request: `GET http://api.jupiterp.com/v1/courses/ratings?courseCode=CMSC330`

### `/v1/courses/details`

[(back to endpoints)](#endpoints)

Get one course's details, whether or not it is offered in the term currently scraped from Testudo.

`/v1/courses` only lists courses offered in that term. This returns the last details scraped for a course, with the term they are from, so a course that has stopped being offered still has a title and description.

#### Query Parameters

| parameter | type | description | example |
| :-- | :--: | :-- | :-- |
| `courseCode` | string | **Required.** One course code. | `PHIL370` |

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `course_code` | string | The course code. |
| `name` | string | The course title. |
| `min_credits` | int | Minimum credits. |
| `max_credits` | int \| null | Maximum credits, when the course is variable-credit. |
| `gen_eds` | string[] \| null | Gen Ed codes. |
| `conditions` | string[] \| null | Prerequisites, restrictions and similar notes. |
| `description` | string \| null | The course description. |
| `last_term` | int \| null | The newest term the course was scraped in, as `YYYYMM`. |
| `updated_at` | string | When these details were last written. |

At most one row. A course never scraped returns `[]`.

#### Example

Request: `GET http://api.jupiterp.com/v1/courses/details?courseCode=PHIL370`

### `/v1/instructors/courses`

[(back to endpoints)](#endpoints)

Get the courses one instructor teaches in the term currently scraped from Testudo, or taught in the two terms before it.

The scraped term follows registration, not the calendar: from October it is the coming spring, so [`/v1/sections`](#-v1-sections-) says nothing about who is teaching the fall term still in session. This endpoint covers that, which is what a review form needs to offer a student the course they are sitting in. Grade data only covers a term months after it ends.

The terms before the scraped one are the two most recent before it, however they were loaded, so at most three terms in total. Only Fall and Spring terms are loaded by hand, as those are the terms a review can name. Each course appears once per term in which the instructor taught it.

#### Query Parameters

| parameter | type | description | example |
| :-- | :--: | :-- | :-- |
| `instructorSlug` | string | **Required.** The instructor's slug. | `john-pepper` |

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `course_code` | string | The course code. |
| `term` | int \| null | Six-digit term code. `null` when the scrape that wrote the scraped term's rows passed no term. |

Newest term first (`null` first, as it is the scraped term), then by course code. An unknown slug returns `[]`.

#### Example

Request: `GET http://api.jupiterp.com/v1/instructors/courses?instructorSlug=john-pepper`

Response:
```
[
  {
    "course_code": "BSCI160",
    "term": 202608
  }
]
```

### `/v1/deptList`

[(back to endpoints)](#endpoints)

Get a list of 4-letter department codes.

#### Query parameters

None

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `dept_code` | string | A unique 4-letter department code |
| `name` | string | The name of the department |
### `/v1/grades` 

[(back to endpoints)](#endpoints)

Gets grade distributions for individual course sections, as released by the University Registrar under the Maryland Public Information Act. Data covers fall and spring terms from Fall 2010 through Spring 2026; winter and summer terms were not released.

For counts aggregated across sections, terms, or instructors, use the `summary` endpoint below.

#### Query parameters

| param | description | example |
|:--|:--|:--|
| `courseCodes` (optional) | A string of one or multiple comma-separated course codes; cannot be combined with `prefix` or `number`. | `courseCodes=CMSC132,MATH141` |
| `prefix` (optional) | The course prefix to match records to; for instance, `CMSC1` would match all CMSC1XX courses. | `prefix=CMSC1` |
| `number` (optional) | The course number to search for across multiple departments. | `number=433` |
| `term` (optional) | A string of equalities/inequalities to filter by term code. Possible expressions are: `eq`, `lte`, `lt`, `gt`, `gte`, `neq`, and `in` for a specific set. For multiple conditions, use multiple `term` arguments. | `term=gte.202008` or `term=in.(202408,202501)` |
| `instructor` (optional) | Return only sections taught by the given instructor, written in "First Last" order. This field is case-sensitive. | `instructor=Larry%20Herman` |
| `instructorSource` (optional) | A comma-separated list of `instructor_source` values to include. Defaults to all, **except** when filtering by `instructor`, `instructorSlug`, or `instructorId`, where it defaults to `reported,lead,testudo` — the same sections the instructor summaries count. `course` attributions are carried from elsewhere in the course and are sometimes wrong; name every tier, `reported,lead,testudo,course`, to include them. | `instructorSource=reported` |
| `gpa` (optional) | A string of equalities/inequalities to filter by computed GPA. | `gpa=gte.3.5` |
| `graded` (optional) | A string of equalities/inequalities to filter by how many students received a letter grade. Useful for excluding sections too small to draw conclusions from. | `graded=gte.30` |
| `limit` (optional) | Maximum number of records to return; defaults to 100, maximum of 500. | `limit=10` |
| `offset` (optional) | How many records to skip when returning results; defaults to 0. | `offset=10` |
| `sortBy` (optional) | A comma-separated list of which columns to sort by, ascending (`.asc`) or descending (`.desc`). | `sortBy=term.desc,sec_code.asc` |

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `term` | int | Six-digit term code: the four-digit year followed by the month the term begins (`01` spring, `08` fall). Fall 2024 is `202408`. |
| `course_code` | string | The course code, matching `course_code` elsewhere in this API. A course that has since been retired will have grade records but no entry in `/v1/courses`. |
| `sec_code` | string | The section code, matching `sec_code` on `/v1/sections`. |
| `instructor` | string or null | The instructor exactly as the Registrar printed them, in "Last, First Middle" order. Null where the release left the field blank. |
| `instructor_name` | string or null | The effective instructor in "First Last" order, suitable for matching against `/v1/instructors`. May be populated where `instructor` is null; see `instructor_source`. |
| `instructor_source` | string or null | How `instructor_name` was determined. `reported` means the Registrar named them on this row. `lead` means the name was carried from the lead section of the same lecture, which is how the release records discussion and lab sections. `course` means it was carried from a different lecture group or a differently-coded offering, and is materially less reliable. Null where no section of the course was named. |
| `total` | int | Students enrolled, as reported. From Fall 2017 this equals the sum of the fifteen grade buckets; in earlier terms it can exceed that sum by a few students whose outcome the older report did not categorize. Prefer `graded` as a denominator when comparing across that boundary. |
| `a_plus`, `a`, `a_minus` … `d_minus`, `f` | int | Students receiving each letter grade. |
| `w` | int | Students who withdrew. |
| `other` | int | Students receiving a non-letter outcome (pass/fail, incomplete, audit, and similar). |
| `graded` | int | Students who received a letter grade; the denominator used for `gpa`. |
| `gpa` | number or null | Mean GPA on the UMD 4.0 scale over `graded` students. Withdrawals and non-letter outcomes are excluded from both the numerator and the denominator. Null where nobody received a letter grade. |

#### Examples

##### Getting every section of a course in one term

Request: `GET http://api.jupiterp.com/v1/grades?courseCodes=CMSC132&term=eq.202408&limit=2`

Response:
```
[
  {
    "term": 202408,
    "course_code": "CMSC132",
    "sec_code": "0101",
    "instructor": "Herman, Larry",
    "instructor_name": "Larry Herman",
    "instructor_source": "reported",
    "total": 32,
    "a_plus": 0,
    "a": 1,
    "a_minus": 4,
    "graded": 30,
    "gpa": 2.583
  },
  {
    "term": 202408,
    "course_code": "CMSC132",
    "sec_code": "0102",
    "instructor": null,
    "instructor_name": "Larry Herman",
    "instructor_source": "lead",
    "total": 34,
    "a_plus": 2,
    "a": 7,
    "a_minus": 5,
    "graded": 34,
    "gpa": 3.118
  }
]
```

Note the second record: the release lists the instructor once against the lecture and leaves the discussion sections blank, so `instructor` is null while `instructor_name` carries the lecturer's name and `instructor_source` records that it was inferred.

### `/v1/grades/summary` 

[(back to endpoints)](#endpoints)

Gets grade distributions with the individual sections summed together. This is usually the endpoint you want: `groupBy=course` answers "how hard is this course", `groupBy=term` answers "has it changed", `groupBy=instructor` answers "who should I take it with", and `groupBy=instructorOverall` answers "how does this professor grade in general".

Note that `instructorOverall` and `instructorTerm` aggregate across every course, so they take no course filter; passing `courseCodes`, `prefix`, or `number` with them returns 400 rather than silently ignoring the filter.

`instructorTerm` and `includeCarried=true` are computed per request, so they must be narrowed: `instructorTerm` requires an instructor filter, and `includeCarried=true` requires a course or an instructor filter. Without one they return 400. The other groupings are precomputed and may be requested unfiltered.

#### Query parameters

| param | description | example |
|:--|:--|:--|
| `groupBy` (optional) | One of `course` (default), `term`, `instructor`, `instructorOverall`, `instructorTerm`, or `courseInstructorTerm`. `course` returns one record per course across every term on file; `term` one record per course per term; `instructor` one record per course per instructor; `instructorOverall` one record per instructor across every course they have taught; `instructorTerm` one record per instructor per term; `courseInstructorTerm` one record per course per instructor per term, and requires a course or instructor filter. | `groupBy=instructorOverall` |
| `includeCarried` (optional) | Only meaningful with `groupBy=instructor`. When true, also counts sections whose instructor was carried across lecture groups (`instructor_source` of `course`). Wider coverage, lower confidence. Defaults to false. | `includeCarried=true` |
| `courseCodes` (optional) | A string of one or multiple comma-separated course codes; cannot be combined with `prefix` or `number`. | `courseCodes=CMSC132` |
| `prefix` (optional) | The course prefix to match records to. | `prefix=CMSC3` |
| `number` (optional) | The course number to search for across multiple departments. | `number=433` |
| `term` (optional) | Equalities/inequalities to filter by term code. Only valid with `groupBy=term`, `groupBy=instructorTerm` or `groupBy=courseInstructorTerm`; the other groupings aggregate across every term on file and will reject this parameter rather than ignore it. | `term=gte.202008` |
| `instructor` (optional) | Return only the given instructor, in "First Last" order. Case-sensitive, exact. **Prefer `instructorSlug`:** the same professor is spelled several different ways across the registrar's grade files, Testudo, and PlanetTerp, so an exact name match silently returns nothing for a large share of instructors. Requires an instructor grouping. | `instructor=Anwar%20Mamat` |
| `instructorSlug` (optional) | Return only the given instructor, by Jupiterp slug. This resolves through instructor identity rather than string equality, so it cannot miss because of a middle name or an accent. Requires an instructor grouping. | `instructorSlug=shane-walsh` |
| `instructorId` (optional) | Return only the given instructor, by numeric id. Requires an instructor grouping. | `instructorId=4711` |
| `gpa` (optional) | Equalities/inequalities to filter by the aggregated GPA. | `gpa=gte.3.0` |
| `minStudents` (optional) | Exclude groups with fewer than this many students who received a letter grade. Applied to `graded`, not `total`: before Fall 2017 the registrar's total includes students whose outcome was never categorized, so it is not comparable across eras, while `graded` is also the GPA denominator. | `minStudents=100` |
| `count` (optional) | If true, the total number of matching records is returned in the `Content-Range` response header. | `count=true` |
| `limit` (optional) | Maximum number of records to return; defaults to 100, maximum of 500. | `limit=10` |
| `offset` (optional) | How many records to skip; defaults to 0. | `offset=10` |
| `sortBy` (optional) | A comma-separated list of which columns to sort by. | `sortBy=gpa.desc` |

#### Output

All groupings return the summed grade buckets (`a_plus` through `other`), `total`, `graded`, and `gpa`, defined exactly as on `/v1/grades`. In addition:

| field | type | description |
| :-- | :--: | :-- |
| `course_code` | string | The course these counts are for. |
| `term` | int | Only present when `groupBy=term`, `instructorTerm` or `courseInstructorTerm`. |
| `instructor` | string | Present on the instructor groupings; the instructor's canonical display name. |
| `instructor_id` | int | Present on the instructor groupings; the Jupiterp instructor id. |
| `instructor_slug` | string | Present on the instructor groupings; the Jupiterp slug, which is the professor page URL segment. |
| `course_count` | int | Only present when `groupBy=instructorOverall` or `instructorTerm`; how many distinct courses are represented. |
| `section_count` | int | How many individual sections were summed. |
| `term_count` | int | How many distinct terms are represented. Not present when `groupBy=term`. |
| `first_term`, `last_term` | int | The earliest and latest term represented. Not present when `groupBy=term`. |

#### Examples

##### How hard is a course, over its whole history

Request: `GET http://api.jupiterp.com/v1/grades/summary?courseCodes=CMSC351`

Response:
```
[
  {
    "course_code": "CMSC351",
    "section_count": 97,
    "term_count": 32,
    "first_term": 201008,
    "last_term": 202601,
    "total": 14969,
    "graded": 13346,
    "a_plus": 450,
    "a": 1578,
    "a_minus": 1153,
    "b_plus": 1313,
    "b": 2169,
    "b_minus": 1441,
    "c_plus": 1263,
    "c": 1583,
    "c_minus": 1002,
    "d_plus": 185,
    "d": 846,
    "d_minus": 70,
    "f": 293,
    "w": 738,
    "other": 791,
    "gpa": 2.699
  }
]
```

##### Comparing instructors for a course

Request: `GET http://api.jupiterp.com/v1/grades/summary?groupBy=instructor&courseCodes=CMSC330&minStudents=1000&sortBy=gpa.desc`

Response:
```
[
  {
    "course_code": "CMSC330",
    "instructor": "Michael W. Hicks",
    "section_count": 37,
    "term_count": 7,
    "first_term": 201301,
    "last_term": 202101,
    "total": 1205,
    "graded": 1076,
    "gpa": 3.123
  },
  {
    "course_code": "CMSC330",
    "instructor": "Roger D. Eastman",
    "section_count": 39,
    "term_count": 5,
    "first_term": 201808,
    "last_term": 202108,
    "total": 1258,
    "graded": 1045,
    "gpa": 3.047
  }
]
```

### `/v1/grades/terms` 

[(back to endpoints)](#endpoints)

Gets every term for which grade data has been loaded, newest first. Takes no parameters. Useful for discovering coverage before querying, since the released data covers fall and spring only.

#### Output

| field | type | description |
| :-- | :--: | :-- |
| `term` | int | Six-digit term code. |
| `section_count` | int | Sections with grade data in this term. |
| `course_count` | int | Distinct courses with grade data in this term. |
| `total` | int | Students enrolled across every section. |
| `graded` | int | Students who received a letter grade. |
| `gpa` | number | Mean GPA across the whole university for the term. |

#### Example

Request: `GET http://api.jupiterp.com/v1/grades/terms`

Response:
```
[
  {
    "term": 202601,
    "section_count": 6543,
    "course_count": 3213,
    "total": 168366,
    "graded": 161397,
    "gpa": 3.488
  },
  {
    "term": 202508,
    "section_count": 7056,
    "course_count": 3263,
    "total": 186608,
    "graded": 176931,
    "gpa": 3.503
  }
]
```
---

# Jupiterp API v1 (reviews)

The endpoints below write, and they are governed differently from the read
endpoints above even though both are served under `/v1`. Writes need things
reads do not: an origin allowlist, authentication, rate limiting, and a captcha.
The read endpoints stay permissive, unauthenticated, and cacheable.

That difference is worth stating plainly, because it is the one thing the shared
prefix hides. **Reads accept requests from any origin. Writes accept them only
from an allowlist** (`V1_ALLOWED_ORIGINS`). A browser on an unrelated domain can
call `GET /v1/courses` and will be refused by `POST /v1/reviews`.

Reviews are **pre-moderated**. Nothing submitted here is publicly visible until
a moderator approves it, and that is true whether the decision is made by a
person or by the automated triage.

| path | method | description |
| :-- | :-- | :-- |
| `/v1/reviews` | GET | Approved reviews for a professor |
| `/v1/reviews` | POST | Submit a review |
| `/v1/reviews/verify/:token` | GET | Confirm an emailed link |
| `/v1/reviews/:id` | DELETE | Withdraw (manage key) |
| `/v1/reviews/:id/report` | POST | Report a published review |
| `/v1/admin/reviews` | GET | Moderation queue (admin key) |
| `/v1/admin/reviews/:id` | PUT | Approve, reject, escalate, or remove |
| `/v1/admin/reports` | GET | Open reports, each with the review it is about (admin key) |
| `/v1/admin/reports/:id` | POST | Dismiss a report, leaving the review up (admin key) |
| `/v1/admin/sweep` | POST | Scheduled maintenance (admin key). Answers `200` when every step succeeded and `207` with a `failures` object when any did not — alert on non-`200`. Refreshes the grade matviews when anything they read has changed, so allow it a couple of minutes. |

## `GET /v1/reviews`

Approved reviews only, newest first unless `sort` says otherwise. Served from a
database view that cannot express an unapproved row and does not contain the
submitter's identity columns at all.

| parameter | description | example |
| :-- | :-- | :-- |
| `instructorSlug` | Whose reviews to return. Required unless `courseCode` is given. | `instructorSlug=shane-walsh` |
| `courseCode` | Restrict to one course. On its own, every professor's reviews for that course. | `courseCode=CMSC132` |
| `sort` (optional) | `newest` (default), `oldest`, `highest` or `lowest`. Rating sorts break ties newest first. | `sort=highest` |
| `rating` (optional) | One star bucket, `1` to `5`: `4` is 4.0 up to but not including 5.0, so a 4.5 counts as four stars. | `rating=4` |
| `source` (optional) | `jupiterp` or `planetterp`. | `source=jupiterp` |
| `limit`, `offset` (optional) | Paging; defaults 25 and 0. | `limit=50` |

Any other value for `sort`, `rating` or `source` is a `400`. Every sort is a
total order, so paging through one with `offset` returns each review exactly
once.

The total is returned in the `Content-Range` header.

Each review carries the `instructor_slug` and `instructor_name` of the professor
it is about, so a course's reviews can be listed without a lookup per row.

Each review carries a `source`: `jupiterp` for reviews submitted here, or
`planetterp` for reviews imported once from PlanetTerp. PlanetTerp reviews have
no `title`, `term` or `edited_at`, are not counted in a professor's
`jupiterp_rating` (their average is already part of `combined_rating` as the
PlanetTerp side of the blend), and cannot be reported.

## `POST /v1/reviews`

```json
{
  "instructor_slug": "shane-walsh",
  "course_code": "CMSC132",
  "term": 202508,
  "rating": 4.5,
  "expected_grade": "A-",
  "title": "Genuinely excellent lecturer",
  "body": "…",
  "email": "student@terpmail.umd.edu",
  "captcha_token": "0.abc…",
  "session_token": "…"
}
```

`rating` is a decimal between 1 and 5 **on a half step** — `4.5` is valid,
`4.3` is not. `email` must be a `terpmail.umd.edu` or `umd.edu` address; it is
stored only as a peppered hash, is never displayed, and is never shown to the
professor. `course_code` and `term` are optional, and `term` must be a Fall or
Spring term, because the grade dataset covers only those.

Responds `202 Accepted` with
`{"status":"verification_sent","session_token":"…"}`.

**The response is identical whether or not that address has already reviewed
this professor.** A distinguishable "you have already reviewed this" would turn
the endpoint into an oracle for "did person X review professor Y", which is the
privacy property the hashing exists to provide.

### Reviewer sessions

The `session_token` in a `202` lets this browser skip the confirmation email
for a while. A session needs two secrets that are kept in different places:
this token, and the review's emailed verification token. After the emailed link
is confirmed, the verify page sends both to
[`POST /v1/reviews/sessions`](#-post-v1-reviews-sessions-) to start the session.
The token on its own does nothing. So does the link on its own, and so does
opening the link in a different browser.

For **24 hours** after that, a submission that sends the token as
`session_token` **with the same `email`** skips the confirmation email. It
responds `201 Created` and goes straight to moderation:

```json
{ "status": "submitted", "manage_key": "…", "message": "…" }
```

Each session allows at most 20 reviews. The per-professor limit, the captcha
and moderation all still apply. A submission
that fails gives its use back. A session is not extended by use. It ends, and
no new one can start, once any review from that address has been rejected.

A token that is expired, used up, revoked or for a different address is
ignored: the submission goes through the email flow and gets a new `202` with
a new token. Because the address has already been proven, a session
submission that duplicates an existing review answers `409`.

Rate limited to 40 per hour per professor across all submitters, which is what
catches a coordinated run on a single professor.

## `GET /v1/reviews/verify/:token`

Confirms the emailed link, moves the review to `pending`, and returns the
manage key once:

```json
{ "status": "verified", "manage_key": "…", "message": "…" }
```

Idempotent: a second visit returns `already_verified` rather than an error,
because mail clients prefetch links and people double-click.

The manage key is also emailed. It cannot be recovered — there is deliberately
no way to link it back to a person.


## `POST /v1/reviews/sessions`

Starts a [reviewer session](#reviewer-sessions). Called by the verify page
after the link has been confirmed:

```json
{ "verify_token": "…", "session_tokens": ["…", "…"] }
```

`session_tokens` is every token this browser holds, at most 20. Responds
`200` with `{"activated": false}` when the link has not been confirmed, has
expired, or none of the tokens belongs to its review, so a failure confirms
nothing about either secret. On success it returns which token is now live, by
its SHA-256 hash, and when it expires:

```json
{ "activated": true, "token_hash": "…", "expires_at": "2026-11-02T20:00:00+00:00" }
```

A session starts only once. Opening the link again cannot restart it.

## `DELETE /v1/reviews/:id`

`Authorization: Bearer <manage key>`.

A withdrawal is a soft delete — the row remains so the one-review-per-person
rule still holds, but the content is actually nulled.

There is no edit endpoint. A published review is final text: the only way to
change what a review says is to withdraw it and write another. Editing after
approval is a way to get innocuous text past a moderator and then replace it,
and re-queueing every edit for moderation solves that at the cost of a flow
where a reviewer can silently republish. Withdrawal carries no such hole, so it
is the one the reviewer keeps.

## `PUT /v1/admin/reviews/:id`

```json
{
  "action": "approve",
  "reason": "…",
  "confidence": 0.93,
  "categories": [],
  "policy_version": "2026-08-14",
  "model": "gemini-2.0-flash-001"
}
```

Two callers with different keys: a human moderator with the admin key, and the
automated triage with a narrowly scoped callback key that authorises this one
route. Which one acted is recorded on every decision.

Idempotent — asking for the state a review is already in is a success, not a
second audit entry. State-guarded — only `pending` and `escalated` reviews are
decidable, and a late retry against a review a human already actioned returns
`409` rather than overturning it. The automated triage may only decide
`pending` reviews: its decision on an `escalated` one is recorded with
`applied: false` and answered `200`, because escalated means a person decides.

`remove` is the one action on a published review. It takes an `approved` review
down (it becomes `rejected`), requires a `reason`, is refused (`403`) for the
triage key, and resolves every open report against the review.

Every call writes an audit row. While shadow mode is on, an automated decision
is recorded with `applied: false` and the review is escalated to a human
instead.

## Errors

| status | meaning |
| :-- | :-- |
| `400` | Validation failed; the message names the field |
| `401` | Missing or wrong key |
| `404` | No such professor or review |
| `409` | Already decided by someone else |
| `410` | Verification link expired |
| `429` | Rate limited |
