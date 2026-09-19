# Sift — Product Pitch

*Sift* is the working name. Replace freely.

## One line

Sift turns the pile of debug logs your users send you into answers: which crashes matter, which errors are spreading, and which app version introduced them — without a single byte leaving your network.

## The problem

A privacy-first messaging app has a support problem that ordinary apps don't.

Ordinary apps ship a crash-reporting SDK. Every crash is collected automatically, aggregated in a vendor dashboard, and ranked by impact. The team wakes up to a prioritized list.

A privacy-first app can't do that. Sending telemetry to a third-party cloud contradicts the promise made to users. So the app does the honest thing instead: when something goes wrong, the user is asked to submit a debug log. The log is scrubbed of personal data on the device, and it arrives as a file in the team's inbox.

That file is where the problem starts.

- Each log is tens of thousands of lines. Finding the relevant part is a manual scroll-and-search job that takes ten to thirty minutes per report.
- Reports are read one at a time. Nobody can say "this error appeared in 40% of reports since version 5.24" because nobody has read all the reports.
- The same crash is rediscovered by different people on different days. There is no memory across reports.
- Volume scales with the user base, but reading capacity doesn't. Beyond a handful of reports a week, the backlog wins.

The team is doing detective work with a magnifying glass when it needs a map.

## The solution

Sift is a self-hosted workbench for debug logs. You drop reports in; it reads them for you.

**Drop in, done.** Upload one report or a hundred. Each is unpacked, parsed, and filed automatically with its device, OS, app version, and the user's message attached.

**See the history.** A timeline shows when reports arrived and how bad they were, at a glance. A quiet week looks quiet. A bad release looks like a red wall. You can also switch to see when the problems actually happened on users' devices, not just when they were reported.

**Read logs like a developer, not like a hostage.** Open any report and the log is colored the way engineers already read logs in their tools: warnings in amber, errors in red, timestamps dimmed out of the way. Filter by severity. Search inside the file. Jump straight to the next problem.

**Problems find you.** Crashes, unhandled exceptions, freezes (on Android, where the log records them; an iOS hang leaves nothing in the log), and errors are detected automatically and flagged in every report. You start from the list of what went wrong, not from line one.

**Understand the whole picture.** Across all reports, Sift shows which errors recur most, how many devices they affect, and how that changes across app versions. The question "is this new?" gets answered in one click.

**You stay in control.** Mark a known error as noise and it stops shouting. Add your own detection patterns for the things only your team knows to look for. Dismiss a false alarm with a note and it drops out of the report's list — until that report is rescanned with changed rules, which re-creates its events; a muted error stays muted through every rescan.

## Why it fits this app specifically

- **Privacy is preserved end to end.** Sift runs on your own machine or server, on your local network, with no internet access required and no external services. Logs never leave the building.
- **It respects the scrubbing.** The app already removes phone numbers, emails, and identifiers before a log is sent. Sift is built to read the scrubbed shapes correctly and never tries to reverse them.
- **It fits the existing workflow.** No changes to the app, no SDK, no new user-facing steps. The report the user already sends is the input.
- **One person can run it.** A single sign-in, no user management, no setup ceremony. Start it and it's ready.

## Who benefits

- **Whoever handles support** gets from "a user sent a log" to "here's the cause" in minutes instead of a coffee-break of scrolling.
- **Whoever ships releases** sees within days whether a release made things better or worse, with numbers.
- **Whoever prioritizes the backlog** gets a list of real problems ranked by how many reports carry them and how often they occur, with the devices each one hits beside it, instead of gut feeling and the loudest complaint.

## What it is not

- Not a crash-reporting SDK. Nothing is added to the app.
- Not a cloud service. There is no account, no subscription, no data leaving your network.
- Not a general log platform. It is purpose-built for the debug-log format your app already produces, which is exactly why it can be small and sharp.

## Scope

**First release** covers Android *and* iOS reports end to end: upload, timeline, viewing, automatic detection, cross-report analysis, and editable detection rules. The two platforms share everything except the file-reading layer — one pipeline, one database, one set of screens, two grammars — so a recurring problem can be ranked across both in the same list.

Further ideas on the shelf: performance trends per release (startup times are already in every log), and export of findings for issue trackers.

## Cost

Sift is a single small program that runs anywhere a container runs — a laptop, a spare desktop, a home server. No licensing, no per-seat pricing, no external dependencies, negligible resource use. The cost is the time to build it once.

## What success looks like

- A new report is triaged in under five minutes, including reading the user's message.
- The top ten recurring problems for the current release are known at all times, with affected-report counts.
- A regression introduced by a release is visible within the first day of reports.
- The team stops rediscovering the same crash.
