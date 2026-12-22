# Chemical Inventory System

Tracks every container of hazardous material in a laboratory, workshop or plant: what it is, where it stands, how much is left and until when it may be used. Before a container goes on a shelf, the program checks the amount limits and the separation rules of that place.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms, CSV import and API with test data. The calculation of limits, separation rules,
units and end dates is covered by unit tests. It has not been used in production. It has not been tested with
real barcode scanners or label printers.

## Features

- **Approval before purchase.** Users request a chemical; a chemical manager classifies and approves, refuses or bans it.
- **Containers** with number, lot, content, place, owner, expiry date and full history. Labels carry a Code 39 barcode.
- **Where to store:** all places where a quantity fits, and the reason for every place that is refused.
- **Limits** per cabinet, room, building or site, for a hazard class, a storage group or one chemical, in kg or L. Limits can be counted together as shares.
- **Separation rules** between storage groups, for the same place or the same room.
- **Exceptions** only by a chemical manager and with a reason, which stays in the history. The dashboard keeps showing the problem.
- **End of use** from the expiry date and the time after opening. Expired material cannot be used until a manager records a test.
- **Stock counts** by scanning. Wrong places are corrected, missing containers are listed and can be written off.
- **Emergency list** per location for the fire brigade, with hazards, UN numbers and amounts, to print or export.
- **Amounts report** with the largest and the average amount of each chemical in a period, for reports to authorities.
- **CSV import** of chemicals and containers that are already on site.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later and nothing else.

    go run .

Open http://127.0.0.1:8066 and enter the setup code printed in the terminal.

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8066` | listen address |
| `DATA_DIR` | `data` | data folder; one running copy per folder |
| `TLS_CERT`, `TLS_KEY` | – | serve HTTPS |
| `COOKIE_SECURE` | – | set to `true` behind an HTTPS proxy |

## Set up

1. Under Storage rules enter the site, the emergency contact, your hazard classes and your storage groups, and which groups must be kept apart.
2. Add the locations from the outside to the inside: building, room, cabinet. Mark rooms or fire compartments, and the places where containers may stand.
3. Add the limits with their source.
4. Import the chemicals, then the containers. The import page shows the columns.
5. Print labels, then run a stock count of the whole site.

The program comes **without** limits, classes or separation rules, because they depend on country, building and permit. Take them from the rules that apply to you, for example:

- your building, fire and environmental permits, and the data plates of your cabinets
- European Union: Directive 2012/18/EU (Seveso III), Annex I, for site thresholds; CLP Regulation (EC) No 1272/2008 for hazard classes
- Germany: TRGS 510 for storage in portable containers
- United States: OSHA 29 CFR 1910.106 and 1910.1200, EPA Tier II reporting under 40 CFR Part 370

Check the current text of each source, and let a qualified person confirm the values you enter.

## Rules and formulas

- Only approved chemicals can be received. Approval needs a storage group and the date of the safety data sheet.
- A limit covers its location and everything inside it. A move inside that area does not change it.
- A chemical with several hazard classes counts in the limit of each class.
- A rule for a room also applies between two cabinets in that room.
- Empty containers no longer count. Containers that were not found still count until they are written off.
- A container found in another place during a count is moved to where it is, even if that breaks a rule. The rule is then shown.
- Banned chemicals cannot be received or used, but can be moved and disposed of.

| Figure | Formula |
|---|---|
| Amount in kg | L × density |
| Amount in L | kg ÷ density; a solid without density counts 1 L per kg, and the limits page says so |
| Counted together | amount 1 ÷ limit 1 + amount 2 ÷ limit 2 + …; at most 100% |
| Several limits in one sum | the largest share of the chemical counts |
| End of use | earlier of expiry date and opening date + usable days |
| Largest amount | highest stock of the chemical at one moment of the period |
| Average amount | sum of (amount × time) ÷ length of the period |
| Right place in a count | (expected − missing − wrong place) ÷ expected |
| CAS check digit | digits from right to left × 1, 2, 3 …; sum modulo 10 |

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Containers | `/containers` | Viewer |
| Chemicals | `/chemicals` | Viewer |
| Where to store | `/check` | Viewer |
| Limits | `/limits` | Viewer |
| Locations | `/locations` | Viewer |
| Emergency list | `/emergency` | Viewer |
| Stock counts | `/counts` | Chemical user |
| Reports | `/reports` | Viewer |
| Import | `/import` | Chemical manager |
| Storage rules | `/storage-rules` | Chemical manager |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
|---|---|
| Viewer | see everything, export, print |
| Chemical user | request chemicals, receive, use, move, correct, empty and dispose of containers, count stock |
| Chemical manager | also decide requests, edit chemicals, limits, locations and storage rules, allow exceptions, set new end dates, write off, import |
| Administrator | also users, API tokens, audit trail, backup |

## API

Create a token under API tokens.

    TOKEN=...
    BASE=http://127.0.0.1:8066/api/v1

    # what is in this container, and may it be used?
    curl "$BASE/container?code=C000001" -H "Authorization: Bearer $TOKEN"

    # a balance records a withdrawal
    curl -X POST $BASE/use -H "Authorization: Bearer $TOKEN" \
      -d '{"code":"C000001","qty":250,"unit":"mL","note":"Batch 17"}'

    # a handheld scanner moves a container
    curl -X POST $BASE/move -H "Authorization: Bearer $TOKEN" \
      -d '{"code":"C000001","location":"C1"}'

    # purchasing asks where a delivery would fit; chemical is the CAS number or the name
    curl "$BASE/check?chemical=64-17-5&qty=20&unit=L" -H "Authorization: Bearer $TOKEN"

    # stock of a location with everything inside, and all limits
    curl "$BASE/stock?location=R10" -H "Authorization: Bearer $TOKEN"
    curl $BASE/limits -H "Authorization: Bearer $TOKEN"

Storage rules cannot be set aside through the API. Refused requests return 422 with `{"error":"..."}`.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/container` | Viewer |
| POST | `/api/v1/use` | Chemical user |
| POST | `/api/v1/move` | Chemical user |
| GET | `/api/v1/check` | Viewer |
| GET | `/api/v1/stock` | Viewer |
| GET | `/api/v1/limits` | Viewer |
<!-- /endpoints -->

## Limits

- This is a record system, not a safety function. It cannot see what really stands in a cabinet, and it does not replace gas detection, ventilation, fire protection or a risk assessment.
- It knows only the rules you enter. It is not legal advice, and no compliance with any regulation is claimed. The amounts report gives numbers for official forms, not the forms.
- It contains no chemical database. Classification, density and storage group come from your safety data sheets.
- Safety data sheets are linked, not stored. Make sure they can be opened when the network is down.
- The labels are inventory labels. They do not replace the hazard label required by GHS or CLP.
- Mixing two chemicals, filling into another container and exposure of people are not recorded.
- Amounts are the content, not the size of the container. Some rules count the full container size.
- Warnings appear on the pages and in the API only. The program sends no messages.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
