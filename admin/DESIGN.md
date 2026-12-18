---
name: Eigenpost admin
description: The admin app of Eigenpost, the self-hosted mail solution.
---

# Design System: Eigenpost admin

## Overview

The admin app uses the webmail's design ([`webmail/DESIGN.md`](../webmail/DESIGN.md)): the shadcn/ui tokens from
`@eigenpost/ui`, Geist, light and dark, colours, contrast and brand. This file adds what is particular to the admin
app. Every page is built from the shared pieces named here; a page that needs a new kind of piece adds it here
and to the shared code first.

## Sidebars

The sidebar is the app's only navigation: no tab strips between a thing's pages, no group headings.

- **Three sidebars.** The server's (Overview first), a domain's while one of its pages is open (`/domains/:d/…`)
  and a brand's (`/brands/:id/…`). A domain's and a brand's start with "← All domains" / "← All brands", then a
  switcher (its name, which opens a search of all of them); picking another keeps the page open.
- **Search** sits at the top of every sidebar, under the brand: Ctrl/⌘K, the same command menu everywhere. It
  finds every page, domain and its pages, brand and its pages, mailbox and person.
- **Collapse buttons.** Pages that belong together sit under one full-width button (icon, name, chevron), named
  by the part of the system they belong to, the same name in the server's and a domain's sidebar: Directory,
  Queue, Observability, Security, Integrations, DNS, Settings. A part with one page is that page, at the top
  level. The button holding the open page opens by itself; otherwise each stays as it was last left on this
  device. Its pages hang under it on a hairline (`border-s`).
- **Icons only.** Folded to icons on a desktop, each collapse button is its icon, and its pages open in a flyout
  beside it, headed by its name. On a phone the sidebar is a sheet that closes once a page is picked.
- **Unavailable pages** stay in the sidebar, disabled, with their reason ("Needs the mail server on this
  machine"); opened by their address they show their title and the same line.
- A page's address names the page, never its collapse button, so regrouping never moves an address. Every old
  address redirects to its page, keeping the query and the `#` part; a `#` that named a part of an old page that
  is now a page of its own goes to that page.

## Defaults and overrides

Whatever a domain can set for itself has a server default, and both sides show it.

- **On the domain's page:** `ServerDefault` ("Server default: …", a link to the server's page), then the
  question with *Use the server default* first and *Set for {domain}* (or the answers that set one) after. A value
  that can come from elsewhere says where it comes from beside the value in force (a `StatusBadge`).
- **On the server's page:** `SetDifferentlyOn` under the header ("Set differently on: a.com, b.com"), each a
  link to that domain's page of the same thing.
- Brands are the same from both sides: a domain's Brand page picks one (or the default design), the brand's
  Used by page lists the domains.

## Pages

- `Page` sets the width by what the page shows, not by where it sits in the sidebar: `wide` for a page of state
  or lists (tables, a thing's page, anything with a `StatusBand`), `form` for a page that is settings or a
  question. A Settings page that shows state, as DNS does, is `wide`.
- `PageHeader` holds the title, an optional count, the page's `lead` right under the title (one line on what the
  page is for; every page has one, an editor like a brand's excepted), and the page's actions on the right. Creating is
  "New …" (New alias, New brand); adding to something that already exists is "Add …" (Add address,
  Add domain).
- Under the header, sections are one `gap-8` apart. A section in a wide page starts with `SectionHeading`
  (the title and its count), which reads exactly as a question's heading: `text-base font-semibold`, no rule
  under it.
- A setting is a `SettingCard`, laid out as Access lays out a question: a plain heading (`text-base
  font-semibold`), what it holds, then its Save. No box and no card title. A page that is one setting
  (`bare`) takes its heading from the page and never repeats it; "Not set" shows under the page's lead. Lists
  saved from their own dialogs (Mail servers) have no Save of their own.
- Every setting says what it is for in one line under its heading (`description`). A brand's sections
  (Identity, Applies to, Dark mode…) are laid out the same way: plain headings, folds with a chevron, no cards.
  A section that isn't a setting says it too, under its `SectionHeading` (`description`).

## One thing's page

A mailbox has its own page inside its domain (the domain's sidebar stays), its tab in the address, so a link
lands on the tab that deals with it. A domain's and a brand's pages are their sidebars' pages, each its own
address.

- `PageTabs` sit under the mailbox's header, one `border-b` with the open tab underlined, every tab of equal
  weight. On a phone they scroll sideways.
- `PageHeader` carries the thing's state as `StatusBadge`s beside the title (`badges`) and its name as the
  `lead`. One or two actions show; the rest, the ones that stop or destroy, go in the header's `RowMenu` (⋯).
  `StepButtons` (previous, next) step through the list the page was opened from; on a phone they and the ⋯
  stay on the title's line and the actions take the row under it.
- A `StatusBand` sits under the header, always visible: a few facts (a label, the value, one quiet line) in one
  `FRAME`, hairlines between them, each a link to the tab where it is dealt with. As many across as it has facts (up to four) on a
  wide page, two in a narrow panel, one under another on a phone. No big numbers, charts or icons; a meter only where a
  limit is being filled, in the meter's own colours. A fact that needs attention says so with a `StatusBadge`.
  A domain's Overview has one too.
- In a list the name links to the thing's page.

## Surfaces

There is one frame for anything that holds rows: `FRAME` (`rounded-xl border bg-card`). Tables, list panels,
the overview's lists, record lists and skeletons all use it. Inside a frame, rows are split by `divide-y`, never
boxed one by one. Cards are the shadcn `Card` (the same radius, a ring instead of a border).

- **Save bar.** Every form on a page or in a drawer saves from `SaveBar`, never from the page header or a loose
  button: the brand editor, a mailbox's limits and every setting alike. A setting's Save sits in a sticky bar at its foot, with a `border-t` on the surface it is in:
  `bg-background`, the surface every setting sits on. It never takes a darker colour than its surface.
  It is the last thing in its setting, and while stuck it sits on the window's bottom edge (past the page
  padding), so nothing ever shows below it.
- **Dialog and wizard footers** are shadcn's `bg-muted/50` band. That band is only for footers.
- **Values to copy** (a redirect address, a scope, a DNS record) are `CopyList` rows: `bg-muted/60`,
  monospace, with a `CopyButton`. They are values to copy, not a list to edit.

## Lists

Every list someone edits is `EntryList` with `EntryField` on top:

- The field is always open. Typing offers what it could add, each with its mark and what it is. Picking adds
  it and empties the field. When nothing can be offered, the field's dropdown says why in a few words.
- Each row is a mark (`size-8 rounded-md bg-muted`, a Lucide icon), the name, an optional detail line, and
  Remove (×) or the row's own actions on the right. An entry that can't be removed shows why in its place.
- Empty is one quiet line inside the frame: "Nothing listed".
- The list's name comes from what is above it: an answer, an option, or a visible heading (`PickList`,
  `labelledBy`). It is never named twice.
- A list picked from what the install knows (domains, users, web addresses) is `PickList`.
- No chips, no textareas of comma-separated values, and no list with its own Add button and footer.
- A list whose entries are made, not picked (send keys), offers the typed name as the new entry ("New send
  key"); picking it makes the entry, and anything shown only once (the key) opens in a dialog with Copy.

Tables are `DataTable` with `SearchField` above and `Pager` below; row actions go in `RowMenu` (⋯). A list of
things to set up (Sign-in providers) is rows in a `FRAME`, each with its mark, as a list panel's rows are.

Empty has one look everywhere: `EmptyLine`, the frame with one quiet line, left-aligned, as an empty panel
reads ("Nothing listed", "No reports", "Nothing waiting"), with an optional action at its end. Never a dashed
box, never centred text.

## Questions

A setting that is a choice is a plain question with `AnswerGroup`: one line per answer, with what it means under
it. A list the answer needs opens under that answer (`ListOption`). A choice that stops something working
(a system mailbox) asks first in both directions: the answer moves only once confirmed.

- Questions say "can", never "may": "Who can sign in?", "What accounts can be added?".
- No "people", "they" or "person": name the thing (users, accounts, addresses).

## Actions

- "Remove" takes something out of a list; "Delete…" destroys it and asks you to type its name
  (`TypeToConfirmDialog`). Other confirmations are `ConfirmDialog`.
- An ellipsis only when the item opens a dialog.
- An action that isn't available stays visible, disabled, with its reason (`UnavailableIf`). It is never hidden.
- Status is a `StatusBadge` with a tone (good, warning, danger, neutral), never coloured text on its own.

## Copy

Labels and essential errors only. No explanatory or reassuring prose. The admin app never mentions the
operator file.
