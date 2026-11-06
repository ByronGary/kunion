-- FinOps Reports (docs/finops.md): each cloud account's cost as the provider
-- answered it, so reports keep history past the provider's own window.
-- The replica holding the finops lock writes; every replica reads.

-- One row per account ("aws:123456789012"); version rises with every write,
-- and replicas that do not collect reload when it changes.
CREATE TABLE IF NOT EXISTS finops_accounts (
  source     text COLLATE "C" PRIMARY KEY,
  version    bigint      NOT NULL DEFAULT 0,
  updated_at timestamptz NOT NULL DEFAULT now()
);

-- Unblended cost by cube (two dimensions), day or month. A refresh
-- replaces a cube's rows over the range it read, in one transaction.
CREATE TABLE IF NOT EXISTS finops_costs (
  source      text COLLATE "C" NOT NULL,
  cube        text COLLATE "C" NOT NULL,
  granularity text COLLATE "C" NOT NULL CHECK (granularity IN ('day', 'month')),
  start_date  date             NOT NULL,
  dim1        text COLLATE "C" NOT NULL,
  dim2        text COLLATE "C" NOT NULL DEFAULT '',
  currency    text COLLATE "C" NOT NULL,
  amount      numeric          NOT NULL,
  PRIMARY KEY (source, cube, granularity, start_date, dim1, dim2, currency)
);

-- The collector's state, the forecast and the budgets, as JSON.
CREATE TABLE IF NOT EXISTS finops_docs (
  source     text COLLATE "C" NOT NULL,
  key        text COLLATE "C" NOT NULL,
  value      jsonb       NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (source, key)
);
