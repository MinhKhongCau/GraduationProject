# Seed data through the UI (Selenium)

Fills an empty MindCare database with ~500 rows per feature by driving the real web UI,
so every row goes through the same validation, events and services as a real user.

```
seed/
├── generate_data.py      # step 1: writes the sample CSV files into data/
├── data/*.csv            # the sample data (committed, deterministic)
├── env/                  # local.env.example, cloud.env.example (+ your gitignored *.env)
├── seeders/              # one UI flow per feature
├── run.py                # step 2: seeds the CSV rows through the browser
└── state/<env>/          # gitignored progress log per environment (resume support)
```

## Features

| Feature (`--features`)     | CSV rows | UI flow                                   | Logged in as        |
| -------------------------- | -------- | ----------------------------------------- | ------------------- |
| `patients`                 | 500      | `/auth/register` (Patient)                | –                   |
| `experts`                  | 500      | `/auth/register` (Expert)                 | –                   |
| `specializations`          | 500      | `/admin/specializations`                  | admin               |
| `assessment_dimensions`    | 500      | `/admin/dimensions`                       | admin               |
| `assessment_option_groups` | 500      | `/admin/option-groups`                    | admin               |
| `assessment_templates`     | 500      | `/admin/templates`                        | admin               |
| `assessment_questions`     | 500      | `/admin/questions` (bulk, 10 per template)| admin               |
| `expert_profiles`          | 500      | `/expert/settings` + `/expert/schedule` (bio, specialization, weekly template, generate slots) | each expert |
| `forum_posts`              | 500      | `/{patient,expert}/forum/new`             | 40 patients + 40 experts |
| `forum_comments`           | 500      | `/{patient,expert}/forum/<slug>`          | same authors        |

Bookings, payments, reviews and withdrawals are **not** seeded: they go through the VNPay
redirect, which cannot be automated against a real payment gateway.

Every seeded account uses the password `Password123!`, e.g. `seed.patient0001@mindcare.test`,
`seed.expert0001@mindcare.test`.

## Usage

Run from `tests-e2e/` with the venv active (`pip install -r requirements.txt`).

```bash
# 1. Generate CSV files (500 rows each; --count 50 for a small set)
python -m seed.generate_data

# 2. Seed everything into the local stack (http://localhost:3000)
python -m seed.run

# Only some features / first N rows / watch the browser
python -m seed.run --features patients,experts --limit 20 --headed

# Progress per feature
python -m seed.run --list
```

Re-running is safe: finished rows are skipped and failed rows are retried. Delete
`seed/state/<env>/` to start over (after resetting the database).

## Switching environment (local ↔ cloud)

Settings come from `seed/env/<env>.env`, falling back to `<env>.env.example`:

```bash
cp seed/env/cloud.env.example seed/env/cloud.env   # set BASE_URL, ADMIN_PASSWORD
python -m seed.run --env cloud
```

Any key can also be overridden for one run: `BASE_URL=http://localhost:3001 python -m seed.run`.
Progress is tracked per environment, so local and cloud runs do not interfere.

| Key                 | Meaning                                                            |
| ------------------- | ------------------------------------------------------------------ |
| `BASE_URL`          | Frontend URL                                                       |
| `ADMIN_EMAIL/PASSWORD` | Admin account for admin-only features                           |
| `HEADLESS`, `WORKERS` | Browser mode and number of parallel browsers                     |
| `API_CALLS_PER_MIN` | Pace for all workers; Kong allows 200 req/min per client IP        |
| `PAGE_TIMEOUT`, `MAX_RETRIES` | Wait time per step and attempts per row                  |
| `CHROME_BINARY`, `CHROMEDRIVER_PATH` | Optional pinned browser/driver (offline machines)  |

A full run is ~5,000 UI submissions and takes about 2–3 hours, mostly because of the
gateway rate limit. On a local stack you can raise Kong's `rate-limiting` limits in
`app/backend/gateway/kong.yml` and `API_CALLS_PER_MIN` together to go faster.

## Fresh local stack: known setup gotchas

- **assessment-service** does not run its migrations on startup. On a new database run
  `docker exec assessment-service alembic upgrade head`, or every assessment feature fails
  with `Internal Server Error`.
- **profile-service / forum-service** start their RabbitMQ consumers only if RabbitMQ is
  up when they boot. If their logs show `failed to connect to RabbitMQ`, restart them
  (`docker restart profile-service forum-service`); otherwise new accounts get no profile
  and `expert_profiles` fails with `Không tìm thấy hồ sơ của bạn`.
