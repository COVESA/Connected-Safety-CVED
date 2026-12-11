#!/usr/bin/env python3
"""
Simulates the License Id Reader tablet app by registering fictitious occupants
with the vehicle's Occupant Manager HTTP API (POST /occupant).

The License Id Reader tablet remains the primary way to register occupants;
this script is a convenience helper for running demos without the tablet.
"""

import argparse
import base64
import json
import os
import sys
import time
import urllib.error
import urllib.request

DEFAULT_URL = os.environ.get("OCCUPANT_MGR_URL", "http://localhost:8090/occupant")

# Fictitious occupants matching the scenarios in infra/vissr/vehicle/trips/makeScenarios.py.
SCENARIOS = {
    "ammDemoTrip": [
        {"licenseId": "DK-4829-1034", "name": "Anna Jensen", "seat": ["1", "1"]},
    ],
    "helsingor": [
        {"licenseId": "DK-4829-1034", "name": "Anna Jensen", "seat": ["1", "1"]},
    ],
    "copenhagen": [
        {"licenseId": "DK-3310-7721", "name": "Mads Hansen", "seat": ["1", "1"]},
        {"licenseId": "DK-3310-7722", "name": "Freja Hansen", "seat": ["1", "2"]},
        {"licenseId": "DK-3310-7723", "name": "Emil Hansen", "seat": ["2", "2"]},
        {"licenseId": "DK-3310-7724", "name": "Ida Hansen", "seat": ["2", "1"]},
    ],
    "rollover": [
        {"licenseId": "SE-7102-8840", "name": "Erik Lindqvist", "seat": ["1", "1"]},
        {"licenseId": "SE-7102-8841", "name": "Sofia Lindqvist", "seat": ["2", "2"]},
        {"licenseId": "SE-7102-8842", "name": "Oskar Lindqvist", "seat": ["1", "3"]},
    ],
    "dearborn": [
        {"licenseId": "MI-9041-5528", "name": "Marcus Reed", "seat": ["1", "1"]},
    ],
}


def b64url(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def make_simulated_jwt(license_id: str, name: str) -> str:
    header = b64url(json.dumps({"alg": "HS256", "typ": "JWT"}, separators=(",", ":")).encode("utf-8"))
    payload = b64url(
        json.dumps({"sub": license_id, "name": name, "iss": "license-id-reader-sim"}, separators=(",", ":")).encode("utf-8")
    )
    signature = b64url(b"simulated-signature")
    return f"{header}.{payload}.{signature}"


def post_occupant(url: str, body: dict) -> dict:
    data = json.dumps(body).encode("utf-8")
    req = urllib.request.Request(url, data=data, headers={"Content-Type": "application/json"}, method="POST")
    with urllib.request.urlopen(req, timeout=5) as resp:
        return json.loads(resp.read().decode("utf-8"))


def post_with_retry(url: str, body: dict, wait_seconds: float) -> dict:
    deadline = time.monotonic() + wait_seconds
    last_err = None
    while True:
        try:
            return post_occupant(url, body)
        except urllib.error.HTTPError as err:
            detail = err.read().decode("utf-8", errors="replace")
            raise RuntimeError(f"Occupant Manager returned HTTP {err.code}: {detail}") from err
        except (urllib.error.URLError, ConnectionError, TimeoutError, OSError) as err:
            last_err = err
            if time.monotonic() >= deadline:
                raise RuntimeError(f"Could not reach Occupant Manager at {url}: {last_err}") from err
            time.sleep(0.5)


def main() -> int:
    parser = argparse.ArgumentParser(description="Simulate occupant registration via the Occupant Manager HTTP API.")
    parser.add_argument(
        "scenario",
        nargs="?",
        default="ammDemoTrip",
        help=f"Scenario name ({', '.join(SCENARIOS)}), default: ammDemoTrip",
    )
    parser.add_argument("--url", default=DEFAULT_URL, help=f"Occupant Manager URL (default: {DEFAULT_URL})")
    parser.add_argument("--wait", type=float, default=30.0, help="Seconds to wait for Occupant Manager (default: 30)")
    parser.add_argument("--reset", action="store_true", help="Only reset (clear) registered occupants")
    args = parser.parse_args()

    try:
        post_with_retry(args.url, {"action": "reset"}, args.wait)
        if args.reset:
            print("Cleared registered occupants.")
            return 0

        if args.scenario not in SCENARIOS:
            print(f"Unknown scenario '{args.scenario}'. Available: {', '.join(SCENARIOS)}", file=sys.stderr)
            return 1

        occupants = SCENARIOS[args.scenario]
        for occ in occupants:
            payload = {
                "action": "set",
                "licenseId": occ["licenseId"],
                "name": occ["name"],
                "seat": occ["seat"],
                "auth": make_simulated_jwt(occ["licenseId"], occ["name"]),
            }
            resp = post_occupant(args.url, payload)
            slot = resp.get("occupant", "?")
            print(
                f"Registered occupant {slot}: {occ['name']} ({occ['licenseId']}), "
                f"row {occ['seat'][0]} seat {occ['seat'][1]}"
            )
        return 0
    except RuntimeError as err:
        print(f"Error: {err}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
