# Demo run sheet (about 20 minutes)

Use this with the Postman collection
([postman/helpdesk-ai.postman_collection.json](../postman/helpdesk-ai.postman_collection.json)).
Keep a terminal open with `docker compose logs -f api`.

| Min | Show | How |
|---|---|---|
| 0–2 | Fresh start | `docker compose up --build`, then `curl localhost:8080/readyz` and `docker compose exec api /app/seed`. |
| 2–5 | Accounts and roles | Postman **1 Auth**: register returns `role: customer`; sending a `role` field gives 400. **2 Admin**: a customer gets 403 on promote; the admin promotes to staff. |
| 5–9 | Tickets | **3 Tickets**: create (201 at once). Log in as Bob: Alice's ticket gives 404. Add a staff internal note; the customer view does not show it. The staff queue is sorted urgent → low. Status rules: staff reply sets `waiting_customer`, customer reply sets `open`, closed gives 409. |
| 9–11 | Knowledge base | **4 Knowledge base**: search `charged twice` (stemming, snippet), CRUD as staff. |
| 11–16 | AI triage | In the logs, `triage done … steps=…`. **5 AI drafts**: the ticket shows `triage_status=done` with category and priority set; the draft is pending; a customer gets 403 on drafts. Approve with an edit: the reply is posted as the staff member and the ticket is `waiting_customer`. Re-run and reject. Seeded ticket 4 is the prompt-injection example: show that the draft is still only a draft and that the priority stayed sensible. |
| 16–18 | Resilience | `docker compose restart api` while a ticket is triaging: the logs show `reset interrupted triage jobs` and `triage resumed`. `GET /admin/stats`. |
| 18–20 | Tests | `docker compose --profile test run --rm test` (go test -race -cover). Point at the scripted fake LLM tests in `internal/triage/triage_test.go` (happy path, bad category, missing draft, runaway loop). |
