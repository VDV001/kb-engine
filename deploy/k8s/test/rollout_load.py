"""Measure delivery of KB requests while replicas are being replaced."""

RPS = 5


def summarize(samples, duration):
    return {"duration_s": duration}


def phase_problem(phase, report):
    return None
