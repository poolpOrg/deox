#!/usr/bin/env python3
"""The full tier's report (ci.yml's report job), after every other job of
a run on main, a merge group or a run by hand:

- the merges the run covers: main's first-parent commits since the last
  finished run of ci.yml on main, which a newer push may have replaced
  while it waited (the runs are coalesced);
- every test the quick tier skips on a pull request
  (scripts/ci-slow-tests.txt) and its result here, read from this run's
  job logs: the full tier is where they run;
- slow-tests.txt, the slow list made again from this run's times, for the
  quick tier of the pull requests after it (uploaded as an artifact; the
  quick tier takes the newest, else the file in the tree);
- on a red whose failed jobs the previous finished run did not fail: a
  comment on each pull request the run covers, naming the failed jobs,
  and one open issue, "main is red", updated with the range and a ready
  `git revert` for each merge in it;
- on a red that was already there (a failed job the previous finished
  run failed too): "already red since SHA", the run where those jobs
  began failing, and the range since main was last green, which is where
  the culprit is; reverts for those merges only, and no comment on the
  pull requests merged after the red began;
- on a green: a comment on the open "main is red" issue, which it closes;
- on a push to main, red or green: the driver's shard weights. A test
  the weights step warned of (scripts/test.sh's stale_weights, "the
  driver's shard weights drift") in this run and in the finished run
  before it keeps one issue, "the driver's shard weights need a
  refresh", open, commented on; a run where no test drifts twice
  closes it. Its title is not a red's, so a query for "is red" does not
  find it.

With REPORT_WORKFLOW=apple.yml it is apple.yml's report instead, after
its macOS and iOS jobs on a push to main: the same red and green, from
apple.yml's own runs on main, on an issue of its own, "main's apple run
is red", which ci.yml's report never closes nor the other way round; no
test table and no slow list.

Run with GH_TOKEN, GITHUB_REPOSITORY, GITHUB_RUN_ID, GITHUB_SHA,
GITHUB_EVENT_NAME, GITHUB_STEP_SUMMARY, and RESULT, "all checks"'s
result (success, failure, or cancelled, which is neither); with DRY_RUN set it posts nothing and prints
what it would. With REPORT_RUN set to a finished run's id, it reports
that run, its sha, event and conclusion read from the API, in place of
GITHUB_RUN_ID's: with DRY_RUN, a report shown again by hand, or by
apple.yml's dispatch with jobs: report. Writes slow-tests.txt in the
working directory (ci.yml's report only)."""
import json, os, re, subprocess, sys, collections


def apple_result(needs):
    """apple.yml's verdict on a push to main, from toJSON(needs): its
    macOS and frames jobs by name. iOS reports without failing the run
    (continue-on-error), and what a failed continue-on-error job reads
    as in needs is not relied on: its result is never read here, so an
    iOS failure alone is no red (failed_jobs still names it when the run
    is red). A failure is red; anything else not a success (cancelled,
    skipped, missing) is neither, and posts nothing."""
    results = [needs.get(job, {}).get("result", "") for job in ("macos", "macos-frames")]
    if "failure" in results:
        return "failure"
    return "success" if all(r == "success" for r in results) else "cancelled"


if sys.argv[1:] == ["--apple-result"]:
    # NEEDS in, the verdict out: apple.yml's rule, for ci-quick-test.sh.
    print(apple_result(json.loads(os.environ.get("NEEDS") or "{}")))
    sys.exit(0)

REPO = os.environ["GITHUB_REPOSITORY"]
RUN = os.environ.get("REPORT_RUN") or os.environ["GITHUB_RUN_ID"]
SHA = os.environ.get("GITHUB_SHA", "")
EVENT = os.environ.get("GITHUB_EVENT_NAME", "")
RESULT = os.environ.get("RESULT", "")
WORKFLOW = os.environ.get("REPORT_WORKFLOW") or "ci.yml"
APPLE = WORKFLOW == "apple.yml"
# The open issue's title begins with this; the two reports' titles do
# not begin with each other's, so neither closes the other's issue.
RED = "main's apple run is red" if APPLE else "main is red"
RUN_NAME = "main's apple run (macOS, iOS)" if APPLE else "main's full run"
# The weights issue's title begins with this: not a red's.
STALE = "the driver's shard weights need a refresh"
GREEN = "main's apple run" if APPLE else "main"
SUMMARY = os.environ.get("GITHUB_STEP_SUMMARY", "/dev/stderr")
# A test is slow over this many seconds of work: the larger of its own
# time and its leaf subtests' sum. A test whose subtests run in parallel
# reports about 0 s at its top-level line (TestPrograms: "0.00s", while
# its 373 subtests are 92 s of work), and was never seen as slow.
SLOW_SECONDS = 3.0


def gh(*args, text=True):
    p = subprocess.run(["gh", *args], capture_output=True, text=text)
    if p.returncode != 0:
        sys.stderr.write(f"gh {' '.join(args)}: {p.stderr if text else p.stderr.decode(errors='replace')}\n")
        return None
    return p.stdout


def api(path):
    out = gh("api", path)
    return json.loads(out) if out else None


IGNORED_JOBS = ("all checks", "report")


if os.environ.get("REPORT_RUN"):
    # A finished run reported again: its own sha, event and conclusion.
    _me = json.loads(gh("api", f"repos/{REPO}/actions/runs/{RUN}") or "{}")
    SHA, EVENT = _me.get("head_sha", ""), _me.get("event", "")
    RESULT = RESULT or _me.get("conclusion") or ""
elif APPLE and not RESULT:
    # apple.yml's report on a push to main: the verdict from its needs.
    RESULT = apple_result(json.loads(os.environ.get("NEEDS") or "{}"))


def compare(base, head):
    """[(sha, subject)]: main's own commits after base up to head, oldest
    first, the first parents only: a pull request merged with a merge
    commit is that merge, not the commits of its branch. The compare is
    read page by page; when the first-parent chain still stops short of
    base, the range is marked cut (CUT), and the report says its list
    may be incomplete rather than name only the newest merges. A range
    from a commit to itself (a run again on the same sha) is empty, and
    not cut."""
    if head and base and (head.startswith(base[:12]) or base.startswith(head[:12])):
        return []
    by, page = {}, 1
    while True:
        cmp = api(f"repos/{REPO}/compare/{base}...{head}?per_page=100&page={page}")
        got = (cmp or {}).get("commits", [])
        by.update((c["sha"], c) for c in got)
        if len(got) < 100:
            break
        page += 1
    chain, sha = [], head
    while True:
        c = by.get(sha) or next((c for k, c in by.items() if k.startswith(sha)), None)
        if not c:
            break
        chain.append(c)
        if not c["parents"]:
            break
        sha = c["parents"][0]["sha"]
    if not (chain and chain[-1]["parents"] and chain[-1]["parents"][0]["sha"].startswith(base[:12])):
        CUT.add((base, head))
    MERGES.update(c["sha"] for c in chain if len(c["parents"]) > 1)
    return [(c["sha"], c["commit"]["message"].splitlines()[0]) for c in reversed(chain)]


# The ranges whose first-parent chain did not reach their base.
CUT = set()


def cut_note(base, head):
    return ("\n(The list may be cut: the compare's first parents did not reach "
            f"{base[:9]}; see git log --first-parent {base[:9]}..{head[:9]}.)\n") if (base, head) in CUT else ""


# The merge commits compare() has seen: a revert of one is git revert -m 1.
MERGES = set()


def revert(sha):
    return f"git revert -m 1 {sha}" if sha in MERGES else f"git revert {sha}"


def failed_jobs(run_id):
    """The names of a run's failed jobs, the verdict and this report aside."""
    names, page = set(), 1
    while True:
        d = api(f"repos/{REPO}/actions/runs/{run_id}/jobs?per_page=100&page={page}")
        if not d:
            break
        names |= {j["name"] for j in d["jobs"] if j["conclusion"] == "failure" and j["name"] not in IGNORED_JOBS}
        if len(d["jobs"]) < 100:
            break
        page += 1
    return names


def main_history():
    """ci.yml's finished runs on main before this one, newest first: a
    success or a failure each (a cancelled run says nothing either way),
    as {id, sha, url, conclusion}."""
    if EVENT != "push":
        return []
    me = api(f"repos/{REPO}/actions/runs/{RUN}")
    runs = api(f"repos/{REPO}/actions/workflows/{WORKFLOW}/runs?branch=main&event=push&status=completed&per_page=50")
    return [{"id": r["id"], "sha": r["head_sha"], "url": r["html_url"], "conclusion": r["conclusion"]}
            for r in (runs or {}).get("workflow_runs", [])
            if r["id"] != int(RUN) and r["created_at"] < me["created_at"] and r["conclusion"] in ("success", "failure")]


def merges_covered(history):
    """(base, [(sha, subject)]) since the last finished main run."""
    if not history:
        return None, []
    base = history[0]["sha"]
    return base, compare(base, SHA)


def red_began(history, failed):
    """For the jobs this run failed that the previous finished run failed
    too: (those jobs, the oldest run of the unbroken red on them, the
    last green run before it or None). (set(), None, None) when the
    previous finished run did not fail any of them."""
    if not history or history[0]["conclusion"] != "failure":
        return set(), None, None
    ongoing = set(failed) & failed_jobs(history[0]["id"])
    if not ongoing:
        return set(), None, None
    start, green = history[0], None
    for r in history[1:]:
        if r["conclusion"] == "success":
            green = r
            break
        if ongoing & failed_jobs(r["id"]):
            start = r
        else:
            break
    if green is None:
        # The red began after a failure on other jobs. That run did not
        # fail the ongoing jobs, but "not failed" may be "skipped" (a job
        # cut short by another's failure), so it is no proof they passed:
        # the range's other end is the last green, older still, a range
        # that may hold more merges than the culprit's but never misses it.
        i = history.index(start)
        green = next((r for r in history[i + 1:] if r["conclusion"] == "success"), None)
    return ongoing, start, green


# The driver's shards' jobs, and the tests their weights step warned
# of in this run (job_tests fills it from the logs it reads).
DRIVER_JOB = "test ./cmd/deox ("
DRIFT = set()
# Whether this run has a driver job that finished: without one, no
# drift is no news, and the weights issue stays as it is.
DRIVER_SEEN = []


def drift_in(log):
    """The tests a driver job's log has a weights drift annotation for,
    as the log shows it ("##[warning]TestX took N s, weighted ..." or
    "... and has no weight"); before the warnings, the step's red said
    the same as an error, which counts too."""
    return set(re.findall(r"##\[(?:warning|error)\](Test\w+) took \d+ s(?:, weighted| and has no weight)", log))


def drift_of(run_id):
    """drift_in over a finished run's driver jobs."""
    names, page = set(), 1
    while True:
        d = api(f"repos/{REPO}/actions/runs/{run_id}/jobs?per_page=100&page={page}")
        if not d:
            break
        for j in d["jobs"]:
            if j["name"].startswith(DRIVER_JOB) and j["conclusion"] in ("success", "failure"):
                names |= drift_in(gh("api", "--allow-escape-sequences", f"repos/{REPO}/actions/jobs/{j['id']}/logs") or "")
        if len(d["jobs"]) < 100:
            break
        page += 1
    return names


def job_tests():
    """({package: {test: (work, result, own)}}, [failed job]) from this
    run's job logs (scripts/test.sh runs go test -v): work, in seconds, is
    the larger of the test's own time and its leaf subtests' sum."""
    jobs = []
    page = 1
    while True:
        d = api(f"repos/{REPO}/actions/runs/{RUN}/jobs?per_page=100&page={page}")
        if not d:
            break
        jobs += d["jobs"]
        if len(d["jobs"]) < 100:
            break
        page += 1
    tests = collections.defaultdict(dict)
    failed = []
    for j in jobs:
        if j["conclusion"] == "failure" and j["name"] not in ("all checks", "report"):
            failed.append(j["name"])
        if j["conclusion"] not in ("success", "failure"):
            continue
        log = gh("api", "--allow-escape-sequences", f"repos/{REPO}/actions/jobs/{j['id']}/logs")
        if not log:
            continue
        if j["name"].startswith(DRIVER_JOB):
            DRIVER_SEEN.append(j["name"])
            DRIFT.update(drift_in(log))
        pend = []
        subs = {}
        for line in log.splitlines():
            line = re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", re.sub(r"^\S+Z ", "", line))
            m = re.match(r"^--- (PASS|SKIP|FAIL): (\w+) \(([\d.]+)s\)", line)
            if m:
                pend.append((m.group(2), float(m.group(3)), m.group(1)))
                continue
            m = re.match(r"^\s+--- (?:PASS|SKIP|FAIL): (\S+) \(([\d.]+)s\)", line)
            if m:
                subs[m.group(1)] = float(m.group(2))
                continue
            m = re.match(r"^(ok|FAIL)\s+github\.com/poolpOrg/deox(?:/(\S+))?\s", line)
            if m and pend:
                pkg = m.group(2) or "."
                # A test several jobs run (a sanitizer's, another
                # backend's, a browser's) keeps its slowest time, as the
                # quick tier's shares must stay short, and its worst
                # result; a skip counts only where nothing ran it.
                #
                # Each test's work: the larger of its own time and the
                # sum of its leaf subtests' (those no other subtest is
                # under), and its own time, kept beside it.
                parents = {n.rsplit("/", 1)[0] for n in subs}
                leaves = collections.Counter()
                for n, secs in subs.items():
                    if n not in parents:
                        leaves[n.split("/", 1)[0]] += secs
                for name, own, res in pend:
                    work = max(own, leaves[name])
                    old = tests[pkg].get(name)
                    if old and res == "SKIP":
                        continue
                    if old and old[1] != "SKIP":
                        if old[0] > work:
                            work, own = old[0], old[2]
                        res = "FAIL" if "FAIL" in (res, old[1]) else res
                    tests[pkg][name] = (work, res, own)
                pend = []
                subs = {}
    return tests, failed


def slow_list():
    try:
        lines = open("scripts/ci-slow-tests.txt").read().splitlines()
    except OSError:
        return []
    return [l.split()[:2] for l in lines if l and not l.startswith("#")]


def main():
    history = main_history()
    base, commits = merges_covered(history)
    if APPLE:
        tests, failed = {}, sorted(failed_jobs(RUN))
    else:
        tests, failed = job_tests()
    out = []
    verdict = {"success": "green", "failure": "red"}.get(RESULT, RESULT or "unknown")
    out.append(f"### {RUN_NAME[0].upper() + RUN_NAME[1:] if APPLE else 'The full tier'}: {verdict}")
    if base:
        out.append(f"\nMerges covered since {base[:9]}, the last finished run on main ({len(commits)}):\n")
        for sha, subj in commits:
            out.append(f"- {sha[:9]} {subj}")
        if cut_note(base, SHA):
            out.append(cut_note(base, SHA))
    elif EVENT == "push":
        out.append("\nNo earlier finished run on main was found: the merges covered are not known.")
    if not APPLE:
        out += tests_and_slow_list(tests)
    # Red is a failure only: a cancelled run (by hand, or a timeout's
    # cancel) posts nothing, and its partial slow list is not uploaded
    # (ci.yml's upload step checks the same).
    if RESULT == "failure":
        out.append(f"\nFailed jobs: {', '.join(failed) or 'see the run'}")
        if commits:
            out += report_red(base, commits, failed, history)
    elif RESULT == "success":
        if EVENT == "push":
            out += report_green()
    else:
        out.append(f"\nThe run ended {RESULT}: nothing posted{'' if APPLE else ', and its slow list is not uploaded'}.")
    if not APPLE and EVENT == "push" and RESULT in ("success", "failure"):
        out += report_weights(history)
    with open(SUMMARY, "a") as f:
        f.write("\n".join(out) + "\n")


def tests_and_slow_list(tests):
    """The slow tests' table for the summary; writes slow-tests.txt."""
    out = []
    slow = slow_list()
    out.append(f"\nThe {len(slow)} tests the quick tier skips on a pull request (scripts/ci-slow-tests.txt), here:\n")
    out.append("| package | test | result | seconds |")
    out.append("|---|---|---|---|")
    notrun = 0
    for pkg, name in slow:
        r = tests.get(pkg, {}).get(name)
        if r:
            out.append(f"| {pkg} | {name} | {r[1].lower()} | {r[0]:.0f} |")
        else:
            notrun += 1
            out.append(f"| {pkg} | {name} | **not run** | |")
    if notrun:
        out.append(f"\n{notrun} of them did not run in this run: a job that runs them was skipped or failed early.")
    # The slow list again, from this run's times.
    with open("slow-tests.txt", "w") as f:
        f.write(f"# The Go tests over {SLOW_SECONDS:.0f} s of work in ci.yml's run {RUN} on {SHA[:9]},\n")
        f.write("# which the quick tier's shares skip: they run in the full tier.\n")
        f.write("# One test a line: PACKAGE TEST SECONDS [pr]. SECONDS is its work, the\n")
        f.write("# larger of its own time and its leaf subtests' sum; pr marks a test whose\n")
        f.write(f"# own time is at most {SLOW_SECONDS:.0f} s (its work is in subtests, most often run in\n")
        f.write("# parallel): it ran in the quick tier's shares until the list counted work,\n")
        f.write("# and runs on a pull request that changes its package's code, in a quick\n")
        f.write("# job of its own (scripts/ci-quick.sh, heavy). Made by scripts/ci-main-report.py.\n")
        n = 0
        for pkg in sorted(tests):
            for name, (work, res, own) in sorted(tests[pkg].items(), key=lambda x: -x[1][0]):
                if work > SLOW_SECONDS:
                    f.write(f"{pkg} {name} {work:.0f}{' pr' if own <= SLOW_SECONDS else ''}\n")
                    n += 1
    out.append(f"\nslow-tests.txt made again from this run: {n} tests over {SLOW_SECONDS:.0f} s of work (artifact slow-tests).")
    return out


def post(*args):
    if os.environ.get("DRY_RUN"):
        sys.stderr.write("would run: gh " + " ".join(args) + "\n")
        return None
    return gh(*args)


def pr_of(subject):
    m = re.search(r"\(#(\d+)\)\s*$", subject)
    return m.group(1) if m else None


def red_issue(prefix=None):
    found = api(f"repos/{REPO}/issues?state=open&per_page=50")
    return next((i for i in (found or []) if i["title"].startswith(prefix or RED) and "pull_request" not in i), None)


def report_weights(history):
    """The weights issue (STALE): open, or commented on, while a test
    drifts in this run and in the finished run before it; closed on a
    run where none does. Lines for the summary."""
    if not history or not DRIVER_SEEN:
        return []
    prev = history[0]
    url = f"https://github.com/{REPO}/actions/runs/{RUN}"
    twice = sorted(DRIFT & drift_of(prev["id"]))
    issue = red_issue(STALE)
    if twice:
        body = (f"{', '.join(twice)} drifted from driver_weights on two finished main runs in a row: "
                f"{prev['sha'][:9]} ({prev['url']}) and {SHA[:9]} ({url}); the weights step's warnings, "
                "\"the driver's shard weights drift\", name each with its time and weight. No red: the shards "
                "are dealt on figures no longer true, and a shard near its timeout is the step's red. The fix "
                "is the refresh of driver_weights in scripts/test.sh; this closes on the first main run where "
                "no test drifts twice.")
        if issue:
            # Once per set of tests: a run that finds the same tests as
            # the issue's last word adds nothing to it.
            n = issue.get("comments", 0)
            last = (api(f"repos/{REPO}/issues/{issue['number']}/comments?per_page=1&page={n}") or [{}])[-1].get("body", "") if n else issue.get("body", "")
            if not last.startswith(f"{', '.join(twice)} drifted"):
                post("api", "-X", "POST", f"repos/{REPO}/issues/{issue['number']}/comments", "-f", f"body={body}")
        else:
            post("api", "-X", "POST", f"repos/{REPO}/issues", "-f", f"title={STALE}: {', '.join(twice)}", "-f", f"body={body}")
        return [f"\nThe driver's weights drift twice running: {', '.join(twice)} ({'#' + str(issue['number']) if issue else 'a new issue'})."]
    if issue:
        post("api", "-X", "POST", f"repos/{REPO}/issues/{issue['number']}/comments", "-f",
             f"body=No test drifted from driver_weights on two main runs in a row at {SHA[:9]} ({url}): closing.")
        post("api", "-X", "PATCH", f"repos/{REPO}/issues/{issue['number']}", "-f", "state=closed")
        return [f"\nThe driver's weights: no test drifts twice; #{issue['number']} closed."]
    return []


def report_red(base, commits, failed, history):
    """Posts the red, and returns its lines for the summary."""
    url = f"https://github.com/{REPO}/actions/runs/{RUN}"
    ongoing, start, green = red_began(history, failed)
    new = [j for j in failed if j not in ongoing]
    lines = []
    body = f"{RED} at {SHA[:9]} ({url}): {', '.join(failed) or 'see the run'}.\n\n"
    if ongoing:
        # Already red: the culprit is in the merges from the last green
        # run up to the run where these jobs began failing, not in this
        # run's newest merges, which came after the red began.
        since = f"already red since {start['sha'][:9]} ({start['url']}) on {', '.join(sorted(ongoing))}"
        lines.append(f"\n{GREEN} is {since}.")
        body += f"It was {since}.\n\n"
        if green:
            culprits = compare(green["sha"], start["sha"])
            body += (f"main was last green at {green['sha'][:9]} ({green['url']}). The red began in these merges:\n\n"
                     + "\n".join(f"- {sha[:9]} {subj}" for sha, subj in culprits)
                     + cut_note(green["sha"], start["sha"])
                     + "\n\nA revert of one of them, if it is the culprit:\n\n```\n"
                     + "\n".join(f"{revert(sha)}   # {subj}" for sha, subj in culprits)
                     + "\n```\n\n")
            lines.append(f"Last green at {green['sha'][:9]}; the red began in {len(culprits)} merge(s) up to {start['sha'][:9]}.")
        else:
            body += "No green run on main was found in the recent history: the range where it began is not known.\n\n"
        body += ("This run's own merges came after the red began, so no revert is offered for them:\n\n"
                 + "\n".join(f"- {sha[:9]} {subj}" for sha, subj in commits) + "\n")
    if new:
        # Jobs that were not failing before: the culprit is in this run's
        # own merges.
        body += (("\n" if ongoing else "") + f"Newly failing here: {', '.join(new)}. This run covers the merges since {base[:9]}:\n\n"
                 + "\n".join(f"- {sha[:9]} {subj}" for sha, subj in commits)
                 + cut_note(base, SHA)
                 + "\n\nA revert of one of them, if it is the culprit:\n\n```\n"
                 + "\n".join(f"{revert(sha)}   # {subj}" for sha, subj in commits)
                 + "\n```\n")
        lines.append(f"Newly failing: {', '.join(new)}; candidates are this run's {len(commits)} merge(s).")
        for sha, subj in commits:
            num = pr_of(subj)
            if num:
                post("api", "-X", "POST", f"repos/{REPO}/issues/{num}/comments", "-f",
                     f"body={RUN_NAME} after this merge is red ({url}): {', '.join(new)}. It covers {len(commits)} merge(s); this one is among the candidates.")
    issue = red_issue()
    if issue:
        post("api", "-X", "POST", f"repos/{REPO}/issues/{issue['number']}/comments", "-f", f"body={body}")
    else:
        title = f"{RED} since {start['sha'][:9]}" if ongoing and not new else f"{RED} at {SHA[:9]}"
        post("api", "-X", "POST", f"repos/{REPO}/issues", "-f", f"title={title}", "-f", f"body={body}")
    return lines


def report_green():
    """A green run on main closes the open red issue (RED)."""
    issue = red_issue()
    if not issue:
        return []
    url = f"https://github.com/{REPO}/actions/runs/{RUN}"
    post("api", "-X", "POST", f"repos/{REPO}/issues/{issue['number']}/comments", "-f",
         f"body={GREEN} is green again at {SHA[:9]} ({url}): closing.")
    post("api", "-X", "PATCH", f"repos/{REPO}/issues/{issue['number']}", "-f", "state=closed")
    return [f"\n{GREEN} is green again: #{issue['number']} commented on and closed."]


if __name__ == "__main__":
    main()
