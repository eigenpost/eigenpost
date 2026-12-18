# Scheduled send

A scheduled message is stored on the mail server, in a folder named `Scheduled`, until its time; Eigenpost's database
keeps only where it is, when to send it and its state, never its subject, body or addresses. The backend sends it at
`sendAt` whether or not the person is online.

On Eigenpost's own mail server (mox), the message is also handed to the mail server at once, which holds it in its
queue and sends it at `sendAt` itself, so it goes out with the webmail stopped. The shape of every route is the same:
the list shows such a message as `waiting` until it has gone. Cancel takes it back from the mail server first, and
Send now asks the mail server to send it at once. Other servers keep the backend's own sending.

Every route needs the access token and that the account is the caller's.

## Routes

| Method and path | Request | Response |
|---|---|---|
| `POST /api/v1/accounts/{accountID}/scheduled` | The [send body](compose-and-drafts.md#the-message-body) (to, cc, bcc, subject, bodies, attachments, `draftUid`, `origin`, `attachOriginals`, `keepAttachments`…) plus `"sendAt": "<RFC 3339>"` | `201 { "uid": 12, "uidValidity": 3, "sendAt": "…", "draftRemoved": true \| false \| null }` |
| `GET /api/v1/accounts/{accountID}/scheduled` | — | `200 { "folder": "Scheduled" \| null, "items": [ { "uid", "uidValidity", "sendAt", "state": "waiting" \| "sending" \| "failed", "failure": null \| "rejected" \| "auth" \| "unreachable" \| "uncertain" } ] }`, earliest `sendAt` first |
| `POST /api/v1/accounts/{accountID}/scheduled/{uid}/send` | — | `202`. It is sent now by the scheduler, and the result shows in the list afterwards |
| `POST /api/v1/accounts/{accountID}/scheduled/{uid}/cancel` | — | `200 { "draftUid": 41 }`. The message is back in Drafts and the schedule is gone |

- `draftRemoved` follows send: `null` without `draftUid`, else whether the draft was removed once the message was
  stored.
- After a scheduled send only `origin` is marked, not the `attachOriginals`.
- `folder` is `null` while the account has no Scheduled folder yet.

**Errors**:

- `400 invalid_request` with field `sendAt`: missing, not RFC 3339, less than 60 s ahead, or more than a year ahead;
- send's own validation errors: recipients, size limits, `409 smtp_not_configured`;
- `404 not_found`: no schedule for that UID;
- `409 schedule_busy`: send now or cancel on a message being sent;
- `409 already_sending`: cancel (and so Edit) on a message the mail server has started sending, or already sent.

## Failure reasons

| `failure` | Meaning | Shown as |
|---|---|---|
| `rejected` | The mail server refused the message or a recipient | "The mail server refused it" |
| `auth` | The stored password was refused | "Sign in again to send it" |
| `unreachable` | Still unreachable 24 h after the time | "The mail server couldn't be reached" |
| `uncertain` | Eigenpost stopped while sending | "May have been sent; check Sent" |

A message that fails stays in Scheduled with `state: "failed"`, and the person gets a push notice
([live-and-notifications.md](live-and-notifications.md#push-payload)):

```json
{ "kind": "notice", "title": "Not sent", "body": "<subject>", "tag": "scheduled:<accountId>:<uid>",
  "open": { "accountId": "…", "folder": "Scheduled", "uid": 12, "uidValidity": 3 } }
```
