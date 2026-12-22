# Andon Alert System

A station calls for help with one press. The app shows the call on a wall board, times how long it
takes for someone to arrive and to solve the problem, and escalates calls that nobody answers.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms and API with test data. It has not been used in production: try it with your
own data and devices first.

## Features

- **Call for help** from a touch panel at each station, or from a physical button through the API.
- **Wall board** with waiting, active and overdue calls. It can be opened without sign-in for wall screens.
- **Call states** from waiting to acknowledged to resolved, with the response and repair time of each call.
- **Targets** for acknowledging and resolving, set per call type and frozen on each call.
- **Escalation levels** per call type that record who should be told, and when, if nobody reacts.
- **Root causes** needed to close a call, so that the report shows what stops the line.
- **Plant layout** of areas, lines and stations, plus shifts that group the report.
- **Response report** and call list, both with CSV export.
- **Lamp status** through the API for stack lights: green, amber, blue, red and flashing.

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

Needs Go 1.24 or newer and no other packages.

    go run .

Open http://127.0.0.1:8001. On the first run the console prints a setup code for creating the first
administrator. Data is kept in the `data` folder.

| Variable | Meaning |
|---|---|
| `ADDR` | Listen address, default `127.0.0.1:8001`. Use `0.0.0.0:8001` so tablets can reach it. |
| `DATA_DIR` | Data folder, default `data` |
| `TLS_CERT`, `TLS_KEY` | Certificate and key files to serve HTTPS |
| `PUBLIC_BOARD` | `true` opens `/wall`, the board without sign-in, for wall screens. Sign-ins end after 12 hours, so a screen that must run for weeks needs this. It shows stations, call types and times, but no names or notes. `/wall?area=1` shows one area. |

## Set up

1. Plant layout: areas, then lines, then stations. The station code is what a physical button sends.
2. Call types: name, button colour, acknowledge target and resolve target. Both count from raising.
3. Escalation levels on each call type: after how many minutes, and who should be told.
4. Root causes, for every type or for one type.
5. Shifts, which only group the report. They may run past midnight and may not overlap.

## How a call works

`waiting` -> `acknowledged` -> `resolved`, or `cancelled` with a reason from the first two.

- A station has at most one open call of each type. Pressing again shows the call that is open.
- A call must be acknowledged before it is resolved, so that the response time is always known.
- Closing needs a root cause.
- Targets are copied onto the call when it is raised. Changing a target does not change old results.
- Every 5 seconds the server records escalation levels that have come due, each once per call. A
  level that came due while the server was off is recorded at the next start with its original due time.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Wall board | `/board` | Viewer |
| Station panels | `/panels` | Team member |
| Calls | `/calls` | Viewer |
| Response report | `/reports` | Viewer |
| Plant layout | `/config/layout` | Team leader |
| Call types | `/config/types` | Team leader |
| Root causes | `/config/causes` | Team leader |
| Shifts | `/config/shifts` | Team leader |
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
| Viewer | Dashboard, board, calls, reports |
| Team member | Also raise, acknowledge, resolve, cancel and add notes |
| Team leader | Also correct root causes and change the setup |
| Administrator | Also users, API tokens, audit trail and backup |

## API

An administrator creates tokens under API tokens. Buttons need the Team member role; lamps need Viewer.

    curl -X POST http://127.0.0.1:8001/api/v1/buttons \
      -H "Authorization: Bearer TOKEN" \
      -d '{"station":"A1-03","type":"MATERIAL","action":"raise"}'

`action` is `raise` (default), `acknowledge` or `cancel`. Raising returns 201 for a new call and 200 when
one is already open, so a button may repeat safely. `by` and `note` are optional.

    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8001/api/v1/lamps?station=A1-03"

Returns `lamp` (`green`, `amber`, `blue`, `red`) and `flash` per station. Poll it from the lamp controller.

    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8001/api/v1/calls?state=open"
    curl -X POST -H "Authorization: Bearer TOKEN" -d '{"by":"Sam"}' http://127.0.0.1:8001/api/v1/calls/12/acknowledge
    curl -X POST -H "Authorization: Bearer TOKEN" \
      -d '{"by":"Sam","cause":"Empty bin","action":"Refilled"}' http://127.0.0.1:8001/api/v1/calls/12/resolve
    curl -X POST -H "Authorization: Bearer TOKEN" -d '{"reason":"Pressed by mistake"}' http://127.0.0.1:8001/api/v1/calls/12/cancel

`GET /api/v1/calls` also takes `since=2025-01-31T06:00:00Z` and returns the newest 500 calls with the total.
POST bodies must be JSON; send `{}` when there is nothing to say. Errors are `{"error":"..."}` with a
4xx status.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| POST | `/api/v1/buttons` | Team member |
| GET | `/api/v1/lamps` | Viewer |
| GET | `/api/v1/calls` | Viewer |
| GET | `/api/v1/calls/{id}` | Viewer |
| POST | `/api/v1/calls/{id}/acknowledge` | Team member |
| POST | `/api/v1/calls/{id}/resolve` | Team member |
| POST | `/api/v1/calls/{id}/cancel` | Team member |
<!-- /endpoints -->

## Limits

- No email, SMS or push messages. Escalation is shown on the board and recorded; the API can feed a messenger.
- No driver for a PLC, button or lamp. The device or a gateway must make HTTP requests.
- No sound on the board.
- One server process, one time zone (the server's). All data is held in memory.
- A reopened problem is a new call.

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
