"""Measure KB availability through a Service during a kind rollout."""

import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from http.client import HTTPConnection, HTTPException
import json
from math import ceil, floor
from pathlib import Path
from queue import SimpleQueue
import subprocess
from threading import Event, Thread
from time import monotonic, sleep

RPS = 5
WORKERS = 8
REQUEST_TIMEOUT = 1
HOST_PORT = 18080
NODE_PORT = 30080
NAMESPACE = "rollout-load"
DEPLOYMENT = "deployment/kbengine"
BASELINE_SECONDS = 4
ROLLOUT_TIMEOUT = 90
NEGATIVE_TIMEOUT = 30
OBSERVATION_PERIOD = 0.25
MIN_OUTAGE_SECONDS = 2


def summarize(samples, duration):
    outcomes = Counter(outcome for outcome, _ in samples)
    requests = sum(outcomes.values()) - outcomes["generator_drop"]
    latency = sorted(ms for outcome, ms in samples if outcome == "ok")
    p95 = latency[ceil(0.95 * len(latency)) - 1] if latency else None
    return {
        "duration_s": round(duration, 3),
        "requests": requests,
        "achieved_rps": round(requests / duration, 3) if duration else 0,
        "p95_ms": round(p95, 3) if p95 is not None else None,
        "outcomes": dict(outcomes),
    }


def summarize_window(samples, start, finish):
    observed = [(at, outcome, ms) for at, outcome, ms in samples if start <= at < finish]
    report = summarize([(outcome, ms) for _, outcome, ms in observed], finish - start)
    report["completed_in_window"] = dict(Counter(
        outcome for at, outcome, ms in observed if ms is not None and at + ms / 1000 <= finish
    ))
    return report


def phase_problem(phase, report):
    outcomes = report["outcomes"]
    if outcomes.get("generator_drop") or report["achieved_rps"] < 0.8 * RPS:
        return "generator missed its request-rate budget"
    completed = report.get("completed_in_window", {})
    if phase == "replacement":
        return None if completed.get("ok", 0) >= 2 else "too few successful requests completed during replacement"
    if phase in ("rolling", "after"):
        return None if outcomes.get("ok", 0) >= 2 else "too few successful requests"
    if phase in ("negative", "negative_without_endpoints"):
        observed = completed if phase == "negative_without_endpoints" else outcomes
        failures = sum(observed.get(name, 0) for name in ("http_error", "timeout", "transport_error"))
        return None if failures >= 2 else "negative control did not observe a service outage"
    if outcomes.get("ok", 0) != report["requests"]:
        return "service errors during the healthy rollout"
    return None


def rollout_verdict(samples, start, finish, origin):
    window = [(at, outcome, ms) for at, outcome, ms in samples if start <= at < finish]
    return {
        "uninterrupted_in_sample": bool(window) and all(outcome == "ok" for _, outcome, _ in window),
        "failures": [
            {"started_s": round(at - origin, 3), "elapsed_ms": round(ms, 3), "outcome": outcome}
            for at, outcome, ms in window
            if outcome not in ("ok", "generator_drop")
        ],
    }


def probe():
    # A fresh TCP connection per request exercises Service routing for each hit.
    conn = HTTPConnection("127.0.0.1", HOST_PORT, timeout=REQUEST_TIMEOUT)
    try:
        conn.request("GET", "/api/stats", headers={"Connection": "close"})
        response = conn.getresponse()
        if response.status != 200:
            return "http_error"
        body = json.loads(response.read(8192))
        return "ok" if isinstance(body, dict) and body.get("total") == 1 else "invalid_body"
    except TimeoutError:
        return "timeout"
    except (HTTPException, OSError):
        return "transport_error"
    except (UnicodeError, ValueError):
        return "invalid_body"
    finally:
        conn.close()


def generate(stop, events):
    period = 1 / RPS
    deadline = monotonic()

    def record():
        started = monotonic()
        outcome = probe()
        events.put((started, outcome, (monotonic() - started) * 1000))

    with ThreadPoolExecutor(max_workers=WORKERS) as workers:
        pending = []
        while not stop.wait(max(0, deadline - monotonic())):
            missed = max(0, floor((monotonic() - deadline) / period))
            for _ in range(missed):
                events.put((deadline, "generator_drop", None))
                deadline += period
            pending = [request for request in pending if not request.done()]
            if len(pending) == WORKERS:
                events.put((deadline, "generator_drop", None))
            else:
                pending.append(workers.submit(record))
            deadline += period


def kubectl(context, *args, allow_failure=False):
    command = ["kubectl", "--context", context, "-n", NAMESPACE, *args]
    result = subprocess.run(command, capture_output=True, text=True, timeout=180, check=False)
    if result.returncode and not allow_failure:
        raise RuntimeError(f"{' '.join(command)}: {result.stdout}{result.stderr}")
    return result


def snapshot(context):
    deployment = json.loads(kubectl(context, "get", DEPLOYMENT, "-o", "json").stdout)
    pods = json.loads(kubectl(context, "get", "pods", "-l", "app.kubernetes.io/name=kbengine", "-o", "json").stdout)
    spec, status = deployment["spec"], deployment["status"]
    return {
        "desired": spec["replicas"],
        "strategy": spec["strategy"],
        "generation": deployment["metadata"]["generation"],
        "observed_generation": status.get("observedGeneration", 0),
        "available": status.get("availableReplicas", 0),
        "ready": status.get("readyReplicas", 0),
        "updated": status.get("updatedReplicas", 0),
        "pods": [{
            "name": pod["metadata"]["name"],
            "uid": pod["metadata"]["uid"],
            "ready": not pod["metadata"].get("deletionTimestamp") and any(
                c["type"] == "Ready" and c["status"] == "True"
                for c in pod["status"].get("conditions", [])
            ),
        } for pod in pods["items"]],
    }


def setup(context, report):
    overlay = str(Path(__file__).resolve().parents[1] / "overlays" / "ci-demo")
    kubectl(context, "create", "namespace", NAMESPACE)
    kubectl(context, "apply", "-k", overlay)
    service = {"spec": {"type": "NodePort", "ports": [{"name": "http", "port": 80, "targetPort": "http", "nodePort": NODE_PORT}]}}
    kubectl(context, "patch", "service/kbengine", "--type=merge", "-p", json.dumps(service))
    kubectl(context, "scale", DEPLOYMENT, "--replicas=2")
    kubectl(context, "rollout", "status", DEPLOYMENT, f"--timeout={ROLLOUT_TIMEOUT}s")
    report["before"] = snapshot(context)
    if report["before"]["ready"] != 2 or report["before"]["available"] != 2:
        raise RuntimeError("two replicas must be ready before the measurement")
    # Start sampling only after kube-proxy has published the Service route.
    deadline = monotonic() + 15
    while probe() != "ok":
        if monotonic() >= deadline:
            raise RuntimeError("NodePort did not serve the synthetic catalog before the measurement")
        sleep(0.5)


def replacement_state(old, generation, state):
    if state["observed_generation"] <= generation:
        return "pending"
    new_pods = [pod for pod in state["pods"] if pod["uid"] not in old]
    if sum(pod["ready"] for pod in new_pods) == 2:
        return "ready" if state["available"] == 2 else "settling"
    return "replacing" if new_pods else "pending"


def observe_replacement(context, baseline, snapshots):
    old = {pod["uid"] for pod in baseline["pods"] if pod["ready"]}
    deadline = monotonic() + ROLLOUT_TIMEOUT
    first_active = last_active = None
    observing = False
    while monotonic() < deadline:
        state = snapshot(context)
        at = monotonic()
        stage = replacement_state(old, baseline["generation"], state)
        if stage == "ready":
            if len(old) != 2 or first_active is None or last_active <= first_active:
                raise RuntimeError("no observable window with the two original pods being replaced")
            return first_active, last_active
        if stage == "replacing":
            if not observing:
                first_active = at
                snapshots["replacement_first"] = state
            last_active = at
            snapshots["replacement_last"] = state
        observing = stage == "replacing"
        sleep(OBSERVATION_PERIOD)
    raise RuntimeError("timed out while observing the two-pod replacement")


def ready_endpoints(context):
    raw = kubectl(context, "get", "endpointslices", "-l", "kubernetes.io/service-name=kbengine", "-o", "json").stdout
    return sum(
        (endpoint.get("conditions") or {}).get("ready") is not False
        for item in json.loads(raw).get("items") or ()
        for endpoint in item.get("endpoints") or ()
    )


def observe_outage(context):
    deadline = monotonic() + NEGATIVE_TIMEOUT
    since = None
    while monotonic() < deadline:
        ready = ready_endpoints(context)
        at = monotonic()
        if ready != 0:
            since = None
        elif since is None:
            since = at
        elif at - since >= MIN_OUTAGE_SECONDS:
            return since, at
        sleep(OBSERVATION_PERIOD)
    raise RuntimeError("negative control did not keep the Service without ready endpoints")


def rollouts(context, report, boundaries, windows):
    snapshots = report["snapshots"]

    def phase(name):
        boundaries.append((name, monotonic()))

    phase("before")
    sleep(BASELINE_SECONDS)
    phase("rolling")
    kubectl(context, "rollout", "restart", DEPLOYMENT)
    windows["replacement"] = observe_replacement(context, snapshots["before"], snapshots)
    kubectl(context, "rollout", "status", DEPLOYMENT, f"--timeout={ROLLOUT_TIMEOUT}s")
    phase("after")
    snapshots["after"] = snapshot(context)
    old = {pod["uid"] for pod in snapshots["before"]["pods"] if pod["ready"]}
    new = {pod["uid"] for pod in snapshots["after"]["pods"] if pod["ready"]}
    if len(old) != 2 or len(new) != 2 or not old.isdisjoint(new):
        raise RuntimeError("the positive rollout did not replace both ready pods")
    sleep(BASELINE_SECONDS)

    phase("negative")
    bad = {"spec": {
        "strategy": {"type": "Recreate", "rollingUpdate": None},
        "template": {"spec": {"containers": [{
            "name": "kbengine", "readinessProbe": {"httpGet": {"path": "/api/nosuchroute"}},
        }]}},
    }}
    kubectl(context, "patch", DEPLOYMENT, "--type=strategic", "-p", json.dumps(bad))
    windows["negative_without_endpoints"] = observe_outage(context)
    result = kubectl(context, "rollout", "status", DEPLOYMENT, f"--timeout={NEGATIVE_TIMEOUT}s", allow_failure=True)
    snapshots["negative"] = snapshot(context)
    snapshots["negative_ready_endpoints"] = ready_endpoints(context)
    if not result.returncode or "timed out waiting" not in result.stdout + result.stderr:
        raise RuntimeError(f"expected the broken rollout to time out: {result.stdout}{result.stderr}")
    if snapshots["negative"]["available"] != 0 or snapshots["negative_ready_endpoints"] != 0:
        raise RuntimeError("negative control left a replica available")


def measure(context, report):
    setup(context, report["snapshots"])
    stop, events, boundaries, windows = Event(), SimpleQueue(), [], {}
    thread = Thread(target=generate, args=(stop, events))
    thread.start()
    try:
        rollouts(context, report, boundaries, windows)
    finally:
        end = monotonic()
        stop.set()
        thread.join()
        samples = []
        while not events.empty():
            samples.append(events.get_nowait())
        phases = {name: (start, finish) for (name, start), (_, finish) in zip(boundaries, boundaries[1:] + [("end", end)])}
        origin = boundaries[0][1] if boundaries else end
        report["observed_windows_s"] = {
            name: [round(start - origin, 3), round(finish - origin, 3)]
            for name, (start, finish) in windows.items()
        }
        for name, (start, finish) in (phases | windows).items():
            report["phases"][name] = summarize_window(samples, start, finish)
        if "rolling" in phases:
            report["rollout_availability"] = rollout_verdict(samples, *phases["rolling"], origin)
        if "after" in phases:
            report["post_rollout_availability"] = rollout_verdict(samples, *phases["after"], origin)

    for name, summary in report["phases"].items():
        problem = phase_problem(name, summary)
        if problem:
            raise RuntimeError(f"{name}: {problem}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--context", required=True, help="kind context for the disposable test cluster")
    parser.add_argument("--report", type=Path, required=True)
    args = parser.parse_args()
    if not args.context.startswith("kind-"):
        parser.error("--context must name a kind context")
    report = {
        "profile": {
            "target_rps": RPS,
            "minimum_achieved_rps": 0.8 * RPS,
            "max_inflight": WORKERS,
            "timeout_s": REQUEST_TIMEOUT,
            "baseline_s": BASELINE_SECONDS,
            "rollout_timeout_s": ROLLOUT_TIMEOUT,
            "negative_timeout_s": NEGATIVE_TIMEOUT,
            "observation_period_s": OBSERVATION_PERIOD,
            "min_outage_window_s": MIN_OUTAGE_SECONDS,
            "ci_step_budget_s": 480,
            "target": f"http://127.0.0.1:{HOST_PORT}/api/stats",
        },
        "snapshots": {},
        "phases": {},
    }
    try:
        measure(args.context, report)
    except Exception as error:
        report["error"] = str(error)
        raise
    finally:
        result = json.dumps(report, indent=2) + "\n"
        args.report.write_text(result)
        print(result, end="")


if __name__ == "__main__":
    main()
