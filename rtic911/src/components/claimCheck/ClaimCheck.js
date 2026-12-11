"use client";

import { Body, Description, H3 } from "@via-ds/components/typography";
import { Card } from "@via-ds/components/card";
import { NOT_AVAILABLE_LABEL } from "@/lib/const/cved.js";

function decodeJwtPayload(token) {
  const parts = token.split(".");
  if (parts.length !== 3) return null;
  try {
    const base64 = parts[1].replace(/-/g, "+").replace(/_/g, "/");
    const padded = base64.padEnd(base64.length + ((4 - (base64.length % 4)) % 4), "=");
    const json = atob(padded);
    const payload = JSON.parse(json);
    return payload && typeof payload === "object" ? payload : null;
  } catch {
    return null;
  }
}

// Each occupant's claim is a credential token (JWT with sub = occupant license ID, or a text claim).
// The Verifier is simulated: the claim is accepted when its JWT sub matches the occupant's license ID
// (or when a non-JWT claim contains the license ID).
export function verifyClaim(claim, licenseId) {
  if (typeof claim !== "string" || !claim) return "missing";
  if (!licenseId) return "unverified";
  const expected = String(licenseId);
  const jwtPayload = decodeJwtPayload(claim);
  if (jwtPayload) {
    return jwtPayload.sub !== undefined && String(jwtPayload.sub) === expected ? "verified" : "unverified";
  }
  return claim.includes(expected) ? "verified" : "unverified";
}

// solid pills, same colors as the status pills
const RESULT = {
  verified: { icon: "✓", text: "Claim verified", background: "#00684A" },
  unverified: { icon: "!", text: "Claim not verified", background: "#DB3030" },
  missing: { icon: "–", text: "No claim received", background: "#5C6C75" },
};

function Pill({ status }) {
  const result = RESULT[status];
  return (
    <span
      className="inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-xs font-semibold text-white whitespace-nowrap"
      style={{ backgroundColor: result.background }}
    >
      <span aria-hidden="true">{result.icon}</span>
      {result.text}
    </span>
  );
}

function summarizeStatuses(statuses) {
  if (statuses.length === 0 || statuses.every((s) => s === "missing")) return "missing";
  if (statuses.every((s) => s === "verified")) return "verified";
  return "unverified";
}

export default function ClaimCheck({ occupants = [] }) {
  const checks = occupants.map((occupant) => ({
    occupant,
    status: verifyClaim(occupant.claim, occupant.licenseId),
  }));
  const overallStatus = summarizeStatuses(checks.map((c) => c.status));

  return (
    <Card background="secondary" density="compact">
      <div className="flex items-center justify-between gap-2">
        <H3>Occupant claims</H3>
        <Pill status={overallStatus} />
      </div>
      {checks.length === 0 ? (
        <Body className="mt-2">{NOT_AVAILABLE_LABEL}</Body>
      ) : (
        <ul className="mt-2 flex flex-col gap-2">
          {checks.map(({ occupant, status }) => {
            const label = occupant.name || `Occupant ${occupant.index}`;
            const payload = typeof occupant.claim === "string" ? decodeJwtPayload(occupant.claim) : null;
            return (
              <li key={occupant.index} className="flex flex-col gap-0.5">
                <div className="flex items-center justify-between gap-2">
                  <Body>
                    <strong>{label}</strong>
                  </Body>
                  {checks.length > 1 && <Pill status={status} />}
                </div>
                <Description className="break-all">
                  {payload?.sub
                    ? `JWT sub=${payload.sub}`
                    : occupant.claim || NOT_AVAILABLE_LABEL}
                </Description>
              </li>
            );
          })}
        </ul>
      )}
      <Description className="mt-2">Checked by the Verifier (simulated)</Description>
    </Card>
  );
}
