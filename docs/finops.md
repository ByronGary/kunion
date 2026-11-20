# FinOps Reports

Reports show what a whole AWS account costs, by calendar month, quarter and year. It covers every service, not only the cluster:
- spend and how it compares with the previous period, or with the same period a year earlier;
- a forecast to the period's end, and status against the budgets in AWS Budgets;
- monthly and daily charts by category: Compute, Database, Storage, Networking, Containers, AI and ML, Analytics, Management and security, and Other;
- a breakdown by category, service, usage type or region, with the biggest changes.

**Export PDF** prints the report laid out for paper.

Reports are read-only. KUnion never stops, deletes, tags or buys anything, and it sends no notifications about costs.

## Contents

1. [How it works](#1-how-it-works)
2. [Turn it on in a cluster](#2-turn-it-on-in-a-cluster)
3. [Run it from a laptop](#3-run-it-from-a-laptop)
4. [IAM policy](#4-iam-policy)
5. [Who can see the reports](#5-who-can-see-the-reports)
6. [What it costs to run](#6-what-it-costs-to-run)
7. [History, freshness and categories](#7-history-freshness-and-categories)
8. [Troubleshooting](#8-troubleshooting)
9. [Flags and Helm values](#9-flags-and-helm-values)

## 1. How it works

- **Source.** KUnion reads unblended cost from AWS Cost Explorer (`GetCostAndUsage`, `GetCostForecast`) and the account's budgets from AWS Budgets. It needs only an IAM role: no Cost and Usage Report, S3 bucket or Athena.
- **Collector.** One replica, the one holding a Postgres advisory lock, reads on a schedule. Every replica serves the reports from the same Postgres store.
- **Cubes.** Cost Explorer groups by at most two dimensions per request, so KUnion keeps a few groupings:
  - service × usage type (categories and the drill-down);
  - service × region;
  - record type (the true total, plus credits, refunds and tax as their own lines);
  - service × category by day (the daily chart).
- **History.** Months already read stay in Postgres, so year-over-year reports keep working after Cost Explorer's 14-month window moves on.

### Which account

KUnion reports on the account its credentials belong to. In an AWS Organization:
- run with credentials for the **management account** to see the whole organization;
- a member account's credentials show that account only.

A profile with `role_arn` (and `external_id`) in the AWS configuration works, as does IRSA or Pod Identity in a cluster.

## 2. Turn it on in a cluster

Reports need the Postgres store (`audit.store: postgres`) and an IAM role with the [policy below](#4-iam-policy), given to KUnion's service account through IRSA or EKS Pod Identity.

```yaml
audit:
  store: postgres
  postgres:
    existingSecret: kunion-pg
serviceAccount:
  annotations:
    eks.amazonaws.com/role-arn: arn:aws:iam::111122223333:role/kunion-costs
finops:
  enabled: true
rbac:
  viewerRoles:
    costsViewer:
      aggregateTo: []   # or [admin], to let namespace admins read the reports
```

Then grant the people who may read the reports the `kunion-costs-viewer` ClusterRole (see [section 5](#5-who-can-see-the-reports)).

Cost Explorer is a global service answered in `us-east-1`. With the chart's egress network policy, its HTTPS rule must reach the Cost Explorer, Budgets and STS endpoints, as it does for the other AWS APIs. In a private VPC, set `finops.endpoint` to a Cost Explorer interface endpoint.

Reports appears under **Costs** in the sidebar once the first refresh has read the history, usually within a minute.

## 3. Run it from a laptop

Remote mode works the same way. KUnion uses the normal AWS credential chain, so any profile with the [policy below](#4-iam-policy) is enough: an IAM user's keys, SSO, or a role.

`hack/finops-local.sh` runs it from a checkout:
- a Postgres in Docker, whose named volume keeps the cost history across restarts;
- KUnion in remote mode on <http://127.0.0.1:8080/#/costs>.

```bash
AWS_PROFILE=my-costs hack/finops-local.sh start   # build, start Postgres and KUnion
hack/finops-local.sh status                       # last refresh, requests this month, errors
hack/finops-local.sh stop                         # the volume stays
```

`KUBE_CONTEXT` picks the cluster for the other pages (default: the current context). The cost reports work without a reachable cluster.

Don't run it as the account's **root user**. KUnion works but warns on the page and in its log, and the root user cannot assume roles. On an account you sign in to as root, create an IAM user with only the policy below and use its access key:

```bash
aws iam create-user --user-name kunion-costs
aws iam put-user-policy --user-name kunion-costs --policy-name kunion-costs-read --policy-document file://kunion-costs.json
aws iam create-access-key --user-name kunion-costs   # store it as a profile, e.g. with aws configure --profile my-costs
```

## 4. IAM policy

Read-only. `sts:GetCallerIdentity`, which KUnion uses to name the account, needs no permission.

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "CostExplorerRead",
      "Effect": "Allow",
      "Action": ["ce:GetCostAndUsage", "ce:GetCostForecast"],
      "Resource": "*"
    },
    {
      "Sid": "BudgetsRead",
      "Effect": "Allow",
      "Action": ["budgets:ViewBudget"],
      "Resource": "arn:aws:budgets::111122223333:budget/*"
    }
  ]
}
```

Without `budgets:ViewBudget` the cost reports still work. The Budgets section says why it is empty, and nothing is read again before the next refresh. The forecast is treated the same way.

## 5. Who can see the reports

The reports cover the whole account, not a namespace, so they have their own permission: `get` on the virtual resource `costs.kunion.io`.
- The chart ships the `kunion-costs-viewer` ClusterRole, aggregated into no built-in role by default.
- Bind it with a ClusterRoleBinding:

```bash
kubectl create clusterrolebinding finance-costs --clusterrole=kunion-costs-viewer --group=finance
```

Without it, the **Reports** entry is hidden and every `/api/v1/finops/*` route answers 403. With `-auth-mode=token` or `none`, every caller is unrestricted.

Cost data stays in KUnion's store and the reader's browser. It is never sent in notifications or to the AI investigator.

## 6. What it costs to run

Cost Explorer charges **$0.01 per request** (each page of an answer counts). A refresh makes about six requests:
- three monthly groupings;
- two daily ones;
- one forecast covering the rest of the year.

AWS Budgets and STS are free.

| | Requests |
|---|---|
| First read (history, then the open window) | about 7 for a small account, more pages for a large one |
| Each refresh (every 8 hours by default) | about 6 |
| A month at the default schedule | about 550, so roughly $5 |

`-finops-ce-max-requests` (100 a day by default) caps the spend. A refresh that reaches the cap stops, keeps what it read and continues the next day. The page footer shows this month's requests and their cost, and `kunion_finops_ce_requests_total` counts them.

Run Reports on **one** KUnion instance per account. Two instances reading the same account pay twice.

## 7. History, freshness and categories

- **History.** The first read reaches 38 months back.
  - An account without Cost Explorer's multi-year data serves 14. KUnion falls back to that, says so in the page footer, and tries the longer history again every 30 days.
  - Turn on multi-year data in the Cost Explorer preferences to backfill up to 38 months.
  - Months before the history are shown as *not read*, never as zero.
- **Freshness.**
  - Cost Explorer updates at least once a day. KUnion reads the current month every 8 hours (`-finops-refresh`).
  - The previous month is read again until the 10th of the next month, for late charges.
  - Once a month the last three months are read again, for credits and refunds.
- **Forecast.** Cost Explorer forecasts the current month as its total, spend to date included. That figure matches AWS Budgets' month-end forecast.
  - The page shows that total, and "still to come" as the total less what the month has cost so far.
  - A quarter or year adds the forecasts of its later months.
- **Running periods.** A month, quarter or year still in progress is compared with the same number of days of the other period, never with all of it:
  - whole months come from monthly data;
  - a partial month comes from daily data, which is kept for 13 months;
  - usage types and regions are compared once the period is over.
- **A partly read comparison.** When the comparison period is only partly read (the history starts within it), its total is shown but no change is computed.
- **Categories.** Each service maps to a category through a fixed table, listed by `GET /api/v1/finops/categories`.
  - "EC2 - Other" is split by usage type: EBS volumes and snapshots go to Storage; NAT gateways, data transfer, Elastic IPs and public IPv4 to Networking.
  - Services the table does not know go to Other, named.
- **Credits, refunds and tax** are their own lines, never folded into a service. The monthly chart stacks charges by category and marks the net total where credits, refunds or tax move it.
- **Currency.** Amounts are in the billing currency. Costs in a second currency are left out and named on the page.

## 8. Troubleshooting

| Symptom | Cause and fix |
|---|---|
| "No cost data yet" | The first refresh has not finished, or the credentials cannot be found: see the message. Check `kunion_dependency_up{dependency="cost-explorer"}` and the server log. |
| Access denied on `ce:GetCostAndUsage` | The role lacks the [policy](#4-iam-policy). |
| "The account serves 14 months of history" | Expected without multi-year data in Cost Explorer. |
| Empty tag breakdown or untagged spend | Tag breakdowns are not in this version. Cost allocation tags must be activated in the Billing console before Cost Explorer reports them. |
| Today's amounts look low | Providers add usage over the next day; daily detail says so for the current month. |
| "Stopped at the daily request cap" | Raise `-finops-ce-max-requests`, or wait for the next UTC day. |
| A refresh keeps failing | It is retried after 1 hour, then 2, 4 and so on up to the refresh interval, so a lasting problem (a missing permission) does not keep paying for requests. |
| "Could not read the budgets" | The role lacks `budgets:ViewBudget`, or AWS Budgets refused. The cost reports are unaffected. |

## 9. Flags and Helm values

| Flag | Helm value | Default | Meaning |
|---|---|---|---|
| `-finops` | `finops.enabled` | off | turn the reports on (needs `-audit-store=postgres`) |
| `-finops-refresh` | `finops.refresh` | `8h` | time between refreshes, at least `1h` |
| `-finops-ce-max-requests` | `finops.maxRequestsPerDay` | 100 | Cost Explorer requests per UTC day |
| `-finops-history-months` | `finops.historyMonths` | 38 | how far back the first read reaches (14 to 38) |
| `-finops-region` | `finops.region` | `us-east-1` | `cn-northwest-1` in the China partition |
| `-finops-endpoint` | `finops.endpoint` | | Cost Explorer endpoint override (VPC endpoint) |

Metrics:
- `kunion_finops_ce_requests_total`
- `kunion_finops_refreshes_total{result}` (`ok`, `error` or `capped`)
- `kunion_finops_leader`
- `kunion_finops_last_refresh_timestamp_seconds`
- `kunion_dependency_up{dependency="cost-explorer"}`

API, all needing `get costs.kunion.io`:
- `/api/v1/finops/summary`, `/breakdown` and `/trend`
- `/api/v1/finops/daily`, `/budgets`, `/categories` and `/sources`

Their fields are in `docs/contracts.md`, under "FinOps Reports".
