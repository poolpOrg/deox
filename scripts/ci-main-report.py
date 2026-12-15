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
- on a red: a comment on each pull request the run covers, naming the
  failed jobs, and one open issue, "main is red", updated with the range
  and a ready `git revert` for each merge in it.

Run with GH_TOKEN, GITHUB_REPOSITORY, GITHUB_RUN_ID, GITHUB_SHA,
GITHUB_EVENT_NAME, GITHUB_STEP_SUMMARY, and RESULT, "all checks"'s
result (success, failure, or cancelled, which is neither); with DRY_RUN set it posts nothing and prints
what it would. Writes slow-tests.txt in the working directory."""
import json, os, re, subprocess, sys, collections

REPO = os.environ["GITHUB_REPOSITORY"]
RUN = os.environ["GITHUB_RUN_ID"]
SHA = os.environ["GITHUB_SHA"]
EVENT = os.environ.get("GITHUB_EVENT_NAME", "")
RESULT = os.environ.get("RESULT", "")
SUMMARY = os.environ.get("GITHUB_STEP_SUMMARY", "/dev/stderr")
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


def merges_covered():
    """(base, [(sha, subject)]) since the last finished main run."""
    if EVENT != "push":
        return None, []
    me = api(f"repos/{REPO}/actions/runs/{RUN}")
    runs = api(f"repos/{REPO}/actions/workflows/ci.yml/runs?branch=main&event=push&status=completed&per_page=30")
    base = None
    for r in (runs or {}).get("workflow_runs", []):
        if r["id"] != int(RUN) and r["created_at"] < me["created_at"] and r["conclusion"] in ("success", "failure"):
            base = r["head_sha"]
            break
    if not base:
        return None, []
    cmp = api(f"repos/{REPO}/compare/{base}...{SHA}")
    commits = [(c["sha"], c["commit"]["message"].splitlines()[0]) for c in (cmp or {}).get("commits", [])]
    return base, commits


def job_tests():
    """({package: {test: (seconds, result)}}, [failed job]) from this run's
    job logs (scripts/test.sh runs go test -v)."""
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
        pend = []
        for line in log.splitlines():
            line = re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", re.sub(r"^\S+Z ", "", line))
            m = re.match(r"^--- (PASS|SKIP|FAIL): (\w+) \(([\d.]+)s\)", line)
            if m:
                pend.append((m.group(2), float(m.group(3)), m.group(1)))
                continue
            m = re.match(r"^(ok|FAIL)\s+github\.com/poolpOrg/deox(?:/(\S+))?\s", line)
            if m and pend:
                pkg = m.group(2) or "."
                # A test several jobs run (a sanitizer's, another
                # backend's, a browser's) keeps its slowest time, as the
                # quick tier's shares must stay short, and its worst
                # result; a skip counts only where nothing ran it.
                for name, secs, res in pend:
                    old = tests[pkg].get(name)
                    if old and res == "SKIP":
                        continue
                    if old and old[1] != "SKIP":
                        secs = max(secs, old[0])
                        res = "FAIL" if "FAIL" in (res, old[1]) else res
                    tests[pkg][name] = (secs, res)
                pend = []
    return tests, failed


def slow_list():
    try:
        lines = open("scripts/ci-slow-tests.txt").read().splitlines()
    except OSError:
        return []
    return [l.split()[:2] for l in lines if l and not l.startswith("#")]


def main():
    base, commits = merges_covered()
    tests, failed = job_tests()
    out = []
    verdict = {"success": "green", "failure": "red"}.get(RESULT, RESULT or "unknown")
    out.append(f"### The full tier: {verdict}")
    if base:
        out.append(f"\nMerges covered since {base[:9]}, the last finished run on main ({len(commits)}):\n")
        for sha, subj in commits:
            out.append(f"- {sha[:9]} {subj}")
    elif EVENT == "push":
        out.append("\nNo earlier finished run on main was found: the merges covered are not known.")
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
        f.write(f"# The Go tests over {SLOW_SECONDS:.0f} s in ci.yml's run {RUN} on {SHA[:9]},\n")
        f.write("# which the quick tier skips: they run in the full tier.\n")
        f.write("# One test a line: PACKAGE TEST SECONDS. Made by scripts/ci-main-report.py.\n")
        n = 0
        for pkg in sorted(tests):
            for name, (secs, res) in sorted(tests[pkg].items(), key=lambda x: -x[1][0]):
                if secs > SLOW_SECONDS:
                    f.write(f"{pkg} {name} {secs:.0f}\n")
                    n += 1
    out.append(f"\nslow-tests.txt made again from this run: {n} tests over {SLOW_SECONDS:.0f} s (artifact slow-tests).")
    # Red is a failure only: a cancelled run (by hand, or a timeout's
    # cancel) posts nothing, and its partial slow list is not uploaded
    # (ci.yml's upload step checks the same).
    if RESULT == "failure":
        out.append(f"\nFailed jobs: {', '.join(failed) or 'see the run'}")
        if commits:
            report_red(base, commits, failed)
    elif RESULT != "success":
        out.append(f"\nThe run ended {RESULT}: nothing posted, and its slow list is not uploaded.")
    with open(SUMMARY, "a") as f:
        f.write("\n".join(out) + "\n")


def post(*args):
    if os.environ.get("DRY_RUN"):
        sys.stderr.write("would run: gh " + " ".join(args) + "\n")
        return None
    return gh(*args)


def report_red(base, commits, failed):
    url = f"https://github.com/{REPO}/actions/runs/{RUN}"
    prs = []
    for sha, subj in commits:
        m = re.search(r"\(#(\d+)\)\s*$", subj)
        if m:
            prs.append((m.group(1), sha, subj))
    body = (f"main is red at {SHA[:9]} ({url}): {', '.join(failed) or 'see the run'}.\n\n"
            f"This run covers the merges since {base[:9]}:\n\n"
            + "\n".join(f"- {sha[:9]} {subj}" for sha, subj in commits)
            + "\n\nA revert of one of them, if it is the culprit:\n\n```\n"
            + "\n".join(f"git revert {sha}   # {subj}" for sha, subj in commits)
            + "\n```\n")
    for num, sha, subj in prs:
        post("api", "-X", "POST", f"repos/{REPO}/issues/{num}/comments", "-f",
           f"body=main's full run after this merge is red ({url}): {', '.join(failed) or 'see the run'}. It covers {len(commits)} merge(s); this one is among the candidates.")
    found = api(f"repos/{REPO}/issues?state=open&per_page=50")
    issue = next((i for i in (found or []) if i["title"].startswith("main is red") and "pull_request" not in i), None)
    if issue:
        post("api", "-X", "POST", f"repos/{REPO}/issues/{issue['number']}/comments", "-f", f"body={body}")
    else:
        post("api", "-X", "POST", f"repos/{REPO}/issues", "-f", f"title=main is red at {SHA[:9]}", "-f", f"body={body}")


if __name__ == "__main__":
    main()
