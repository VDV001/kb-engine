"""Read the checkout's tags on stdin and emit safe GitHub step outputs."""
import re
import sys

NUMBER = r"(?:0|[1-9][0-9]*)"
STABLE = re.compile(rf"v({NUMBER})\.({NUMBER})\.({NUMBER})")
# SemVer prerelease identifiers are nonempty. Numeric identifiers have no
# leading zeroes. Build metadata (+) isn't a valid Docker tag character.
IDENT = rf"(?:{NUMBER}|[0-9]*[A-Za-z-][A-Za-z0-9-]*)"
PREVIEW = re.compile(rf"{STABLE.pattern}-{IDENT}(?:\.{IDENT})*")


def version(match):
    return tuple(map(int, match.groups()))


def plan(tag, result, repository, build="", digest=""):
    if result != "success" or len(tag) > 129:
        return
    stable = STABLE.fullmatch(tag)
    if not stable and not PREVIEW.fullmatch(tag):
        return
    name = "ghcr.io/" + repository.lower()
    print(f"image={name}:{tag[1:]}")
    if not stable or build != "success" or not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
        return
    # A rerun must see its tag in the full history and no newer stable tag.
    versions = [version(m) for tag in map(str.strip, sys.stdin) if len(tag) <= 129 and (m := STABLE.fullmatch(tag))]
    if max(versions, default=None) == version(stable):
        print(f"minor={stable[1]}.{stable[2]}")


if __name__ == "__main__":
    plan(*sys.argv[1:])
