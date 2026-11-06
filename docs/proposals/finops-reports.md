# Scope: FinOps reports for KUnion

Status: approved 2026-11-04 (see Decisions) · phase 1 (Reports) built 2026-11-05: `docs/finops.md`, contracts in `docs/contracts.md` "FinOps Reports". Later phases not started.

## Why

KUnion shows what a cluster is doing and who owns it. It does not show what the cloud costs. Today the only money on screen is the price of persistent volumes and the "Cost and waste" panel on the Overview.

Teams answer cost questions in the billing console or a spreadsheet: *what did we spend last month, last quarter, this year? What changed, and who owns it? Will we go over budget?* The answers come late and nobody checks them regularly.

This proposal adds **Reports**: a cost area in the KUnion web UI with charts and tables by month, quarter and year. It is not a terminal tool and not a chat agent. It covers whole cloud accounts, starting with AWS. Azure comes later behind the same interface.

## Who it's for

- **The account owner or FinOps lead:** reads the monthly, quarterly and yearly reports, checks budgets and forecasts, and exports them.
- **Team leads:** see spend for their team, by the allocation tag or by the namespaces they own (`kunion.io/owner`).
- **Platform engineers:** see what the clusters cost, how much capacity sits idle, and what runs around the clock.

Account-wide reports need a new viewer role (see Security). Kubernetes cost for a namespace follows the RBAC scoping every page already uses.

## What's on it

### Period picker (every report)

```
Reports   [ Month | Quarter | Year ]   ‹  October 2026  ›   compare with [ previous period ▾ | same period last year ]
```

- **Periods:** months, quarters (Q1 is January to March) and years are calendar periods.
- **Current period:** shows period-to-date plus a forecast to the period's end.
- **Metric:** all amounts are **unblended** cost.

### Wireframe (desktop)

```
┌──────────────────────────────────────────────────────────────────────────────────────────────┐
│ Spend  $4,812.40       vs Sep  ▼ 12%       Forecast  —           Budget "Production" ● under │
│ October 2026           vs Oct 2025 ▲ 31%   (closed period)       $5,000/mo · 96% used        │
├──────────────────────────────────────────────────────────────────────────────────────────────┤
│ Trend, last 13 months, stacked by category (Compute, Database, Storage, …)    [Show data]    │
│  ▇                                                                                           │
│  ▇ ▇                                                                                         │
│  ▇ ▇ ▅    ┄┄ forecast                                                                        │
│ ─────────────────────────────────────────────────── budget line                              │
├───────────────────────────────────────────────┬──────────────────────────────────────────────┤
│ Breakdown [category ▾ | service | region | tag]│ Top movers vs previous period               │
│ Category         Oct      Sep      Δ     Δ%   │ ▼ Compute           −$450.45                 │
│ Compute       2960.10  3410.55 −450.45  −13%  │ ▲ Database          +$88.20                  │
│ Database       702.80   614.60  +88.20  +14%  │                                              │
│ …                                             │                                              │
├───────────────────────────────────────────────┴──────────────────────────────────────────────┤
│ Always on: 14 instances running for 30+ days, about $2,140 a month on demand      [Resources]│
└──────────────────────────────────────────────────────────────────────────────────────────────┘
                                                                              [ Export PDF ]
```

### Reports (v1)

| Report | Contents | AWS source |
|---|---|---|
| **Summary** | Total for the period, change versus the previous period and versus the same period last year, forecast to the period's end, budget status | `GetCostAndUsage`, `GetCostForecast`, Budgets `DescribeBudgets` |
| **Categories** | Spend by category (Compute, Database, Storage, Networking, Containers, AI and ML, Analytics, Management and security, Other), each drilling down to its services and usage types | `GetCostAndUsage` (service × usage type) |
| **Trend** | Monthly bars for the last 13 months (or since history starts), stacked by category or service, with the budget and forecast drawn on | `GetCostAndUsage` (monthly) |
| **Breakdown** | One table by category, service, region or allocation tag: this period, previous period, change, change % | `GetCostAndUsage` (group by) |
| **Top movers** | The largest increases and decreases against the comparison period | derived |
| **Budgets** | Each budget's actual and forecast against its limit, and its breach history by month | Budgets |
| **Daily detail** | Daily bars inside one month, to find the day something started | `GetCostAndUsage` (daily) |

Credits, refunds and tax are shown as their own lines (`RECORD_TYPE`), never folded into a service's total.

### Categories

Categories come from a fixed table in Go (`internal/finops/categories.go`), versioned with KUnion and shown in the UI so a reader can see why a line landed where it did.

- **By service:**
  - Compute: EC2 instances, Lambda, Fargate, Lightsail, App Runner.
  - Database: RDS and Aurora, DynamoDB, ElastiCache, Redshift, DocumentDB, Neptune.
  - Containers: EKS control plane, ECR, ECS.
  - Other categories follow the same pattern.
- **By usage type, for mixed services:** Cost Explorer's "EC2 - Other" holds volumes, snapshots, NAT gateways, data transfer and Elastic IPs, so KUnion splits it:
  - `EBS:VolumeUsage*` and `EBS:SnapshotUsage*` go to Storage.
  - `NatGateway-*`, `DataTransfer-*` and `ElasticIP:*` go to Networking.
  - Public IPv4 addresses under Amazon VPC also go to Networking.
- **Other:** a service the table doesn't know lands in Other, listed by name. A test keeps the table in step with the service names seen in the demo data.

### Charts

- **Library:** SVG through the existing `chartMath.ts` helpers. No chart library, and system fonts only, as on every page.
- **Readable without colour:** each chart has a "Show data" table. Series are labelled directly and kept in the same order everywhere. Budget state uses shape plus label (`◆ over`, `▲ forecast over`, `● under`), never colour alone.
- **Export PDF:** the button opens the browser's print dialog on a report layout made for paper, and the reader picks "Save as PDF".
  - The layout has a cover line (account, period, generated at), one section per report and page breaks between them.
  - It shows light theme even when the page is dark, with every chart's data table printed under it.
  - SVG charts print sharp. No PDF library is needed, and it works air-gapped.
- **UI only:** reports live in the web UI and its PDF export. There are no notifications (Slack, email or Alertmanager) for now.

## Data sources

### AWS, v1: Cost Explorer and Budgets

- **Why Cost Explorer, not CUR:** Cost Explorer needs only IAM permissions. A CUR 2.0 export needs an S3 bucket, Athena and Glue first, and most single accounts have no export. CUR 2.0 is a later, optional source (phase 5) for line-item and hourly detail, and for EKS split cost allocation.
- **History:** Cost Explorer serves 14 months by default. Longer monthly history (up to 38 months) needs multi-year data turned on in Cost Explorer's preferences.
  - Reports **require the Postgres store** (`-pg-dsn`). KUnion keeps every month it has read there, so year-over-year and multi-year reports keep working past Cost Explorer's window.
  - The server refuses to start with `-finops` and no Postgres.
- **Freshness:** Cost Explorer refreshes at least once every 24 hours.
  - KUnion re-reads the current month every 8 hours by default (`-finops-refresh`).
  - It re-reads the previous month until the 10th of the next month, to catch late charges.
  - Once a month it re-reads the last 3 months for credits and refunds. Other closed months are frozen.
- **Request cost:** Cost Explorer charges $0.01 per request, page included.
  - A standalone account needs about 6 requests per refresh, about $5 a month at the default schedule.
  - The first backfill is about 30 requests.
  - `-finops-ce-max-requests` caps requests per day. `kunion_finops_ce_requests_total` counts them, and the Reports page shows the month's request cost.
- **One collector per account:** Reports cover the whole account, so one KUnion instance collects for it.
  - Within that instance, a single replica collects, using the same leader lock as alerts.
  - In a fleet of clusters, turn Reports on (`-finops`) for one instance per payer account. Two collectors on one account would double the Cost Explorer bill.
- **Organizations:**
  - Inside an AWS Organization, KUnion assumes a read-only role in the management account, protected by an External ID, and names accounts through `organizations:ListAccounts`.
  - A standalone account needs neither.

### Kubernetes allocation (built into KUnion)

Phase 3 splits a cluster's node cost across its pods:

- **Node prices:** on-demand rates from the Pricing API, and spot rates from EC2 spot price history.
- **Pod share:** each pod is charged by the larger of its requests and its usage (CPU and memory, from Prometheus), and rolled up to namespace, workload and owner team.
- **Idle:** capacity nobody requested is shown as idle per pool.
- **Reconciliation:** the total is checked against the bill's EC2 lines for the cluster's instances. This needs the cluster's tags activated as cost allocation tags.

This reuses what KUnion already has: the node and pool inventory, requests and usage, owners, and storage pricing (`internal/detectors/pricing.go`).

### Azure (later, same interface)

- **Data:** the Cost Management Query API at subscription or billing-account scope (daily or monthly, grouped by service, resource group, location or tag), the Forecast and Budgets APIs, and the public Retail Prices API for node rates.
- **Auth:** workload identity federation or a service principal with Cost Management Reader.
- **Implementation:** plain REST over the standard library in a new `internal/azure` package, with no Azure SDK, enforced by the dependency test like the existing AWS packages.

### One shape for every provider

A `finops.Source` returns rows of {day, provider, account, service, region, tags, metric, amount, currency}:

- AWS `LINKED_ACCOUNT` and Azure subscription map to *account*.
- AWS `SERVICE` and Azure service name map to *service*.
- AWS `REGION` and Azure resource location map to *region*.

Totals are kept per billing currency. There is no exchange-rate conversion in v1, and totals in different currencies are never added together.

## Security and access

- **Read-only:**
  - AWS actions: `ce:GetCostAndUsage`, `ce:GetCostForecast`, `ce:GetDimensionValues`, `ce:GetTags`, `ce:ListCostAllocationTags`, `ce:GetAnomalies`, `ce:GetSavingsPlans*`, `ce:GetReservation*`, `budgets:ViewBudget`, `organizations:ListAccounts`.
  - For phase 2's resource audit: `ec2:Describe*`, `elasticloadbalancing:Describe*`, `rds:DescribeDBInstances`, `pricing:GetProducts`.
  - KUnion never stops, deletes, tags or buys anything.
- **Credentials:**
  - In EKS: IRSA or Pod Identity, like CloudWatch and the investigator.
  - In remote mode on a laptop: the normal AWS credential chain, for example a profile signed in with `aws login`.
  - The setup steps and connection test warn when the identity is the root user and generate a least-privilege role instead.
- **Who sees it:**
  - Account-wide reports need `get` on the virtual resource `costs.kunion.io`. The chart ships a `costs-viewer` role for it, and the check is the same SubjectAccessReview pattern as `settings.kunion.io`.
  - Kubernetes allocation for a namespace is visible to anyone who can see that namespace.
- **Off by default:** `-finops` on the server and `finops.enabled` in the chart. Until a source is configured, the routes answer 503 and the sidebar entry stays hidden.
- **Nothing leaves:** cost data stays in KUnion's store and the reader's browser. It is not sent in notifications or to the AI investigator.

## API

All routes are scoped like every other, and cached per refresh.

| Route | Answers |
|---|---|
| `GET /api/v1/finops/summary?period=month\|quarter\|year&at=2026-10&compare=previous\|year` | totals, comparison, forecast, budget status |
| `GET /api/v1/finops/trend?from=&to=&by=category\|service` and `GET /api/v1/finops/daily?month=&by=` | the series behind the trend and daily charts (as built: two routes; account and tag groupings come with Organizations and tag hygiene in phase 2) |
| `GET /api/v1/finops/breakdown?period=&at=&groupBy=&compare=` | breakdown, category drill-down and movers rows |
| `GET /api/v1/finops/budgets` | budgets with monthly actual, forecast and breaches |
| `GET /api/v1/finops/categories` | the category table: categories, their services and usage-type rules |
| `GET /api/v1/finops/sources` | per-provider health, last refresh, history window, request cost this month |

Amounts are unblended. The PDF export is built in the browser from these same routes, so there is no export route.

`/api/v1/info` gains the `finops` capability. Response types are mirrored in `web/src/types.ts`, and report logic (calendar periods and quarters, comparisons, movers, categories) lives in a pure, tested `finops.ts`.

## Delivery

| Phase | Contents |
|---|---|
| 1. Reports | AWS Cost Explorer and Budgets source, the category table, Postgres history, the seven reports with month, quarter and year, PDF export, demo data, chart values and RBAC, docs. First test target: a standalone account (see below) |
| 2. Oversight | Resource audit with run-rates: always-on instances, stopped instances with volumes, unattached volumes, idle public IPv4 and Elastic IPs. Savings Plans and RI coverage and utilization (shown only when present), anomalies, tag hygiene (spend without the allocation tag; inactive allocation tags with setup steps). Forecast over budget and month-over-month jumps shown in the UI on Reports and the Overview, with no notifications |
| 3. Kubernetes allocation | Node pricing, pod, namespace, workload and owner cost, idle capacity, reconciliation to the bill |
| 4. Azure | Cost Management, Forecast, Budgets and Retail Prices behind `finops.Source`. AKS allocation if KUnion runs on AKS |
| 5. CUR 2.0 (optional) | Athena source for line-item and hourly detail and EKS split cost allocation, for accounts that already export CUR |

### First test target

The first account v1 runs against has the minimal setup most single accounts have:
- It is standalone, with no Organization.
- It has one monthly cost budget.
- It has no CUR or Data Exports.
- It has 14 months of Cost Explorer history.
- Its user tags exist but none is activated for cost allocation.
- It has no anomaly monitor.
- Nearly all of its spend is one always-on on-demand instance, and one month went over budget.

So phase 1 must be fully useful with only Cost Explorer and Budgets. Phase 2's tag-hygiene and always-on findings should flag exactly that account's two gaps.

## Out of scope (v1)

- Writing anything to a cloud account (stopping instances, rightsizing, buying commitments).
- Notifications of any kind (Slack, email, Alertmanager). Reports stay in the UI and its PDF export for now.
- CSV and JSON exports, amortized and net amortized cost, and fiscal years that don't start in January.
- Exchange-rate conversion and chargeback invoices.
- A chat or terminal interface. The investigator may get a read-only costs tool later.
- GCP.

## Styling and charts

Today the UI depends only on React 19 at run time. It has one stylesheet themed by CSS variables (light and dark), and its charts are SVG drawn on the tested helpers in `chartMath.ts`.

- **Tailwind:** styles layout, spacing and type, and is generated at build time, so it works air-gapped. It can use the existing CSS variables as its theme and system fonts. It does not draw charts, and adding it means a second styling system next to `styles.css`.
- **Charts, own SVG:** stacked bars, category bars, drill-down tables, sparklines and budget and forecast lines extend the existing helpers. This adds no run-time dependency, matches every other page, and prints sharp to PDF.
- **Charts, a library (for example Recharts):** gives more chart types and interaction sooner. It adds weight to a bundle that is already about 540 kB, and its accessibility and print output need checking.

**Chosen:** own SVG charts and the existing stylesheet, with no Tailwind and no chart library. New chart math (stacked bars, category shares, period comparisons) goes into tested pure modules next to `chartMath.ts`.

## Decisions (2026-11-04)

- **Reach:** whole cloud accounts, not only what the clusters cost. One KUnion instance collects per account.
- **Form:** a reports extension in the KUnion UI with charts by month, quarter and year. Not a terminal tool and not a chat agent.
- **Delivery:** UI only, with PDF export. No Slack or other notifications for now.
- **Periods and metric:** calendar year (Q1 starts in January). Unblended cost.
- **Storage:** Reports require Postgres.
- **UI stack:** own SVG charts on the existing stylesheet. No Tailwind, no chart library.
- **Providers:** AWS first. Azure later behind the same `finops.Source` interface.
- **Kubernetes allocation:** built into KUnion (not OpenCost).
- **References:**
  - [ravikiranvm/aws-finops-dashboard](https://github.com/ravikiranvm/aws-finops-dashboard): a terminal tool; its report contents and resource audit informed the reports here.
  - [aws-samples/sample-finops-agent](https://github.com/aws-samples/sample-finops-agent): an MCP agent; informed the cross-account role with an External ID and CUR 2.0 as the detailed source.
