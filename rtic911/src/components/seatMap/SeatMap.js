"use client";

import { Body, Description } from "@via-ds/components/typography";
import { NOT_AVAILABLE_LABEL } from "@/lib/const/cved.js";

const SEAT_SIZE = 44;
const OCCUPIED_COLOR = "#DB3030"; // same red as the "new" status pill

// Seat positions of the occupants, front row at the top, seats left to right as seen from the rear.
// CVED v0.3.1 reports each occupant's row and seat index without a vehicle layout, so the grid sizes
// itself to fit all occupied seats (at least 2 rows × 2 seats).
export default function SeatMap({ occupants = [] }) {
  const seated = occupants.filter(
    (o) => Number.isInteger(o.seatRow) && o.seatRow > 0 && Number.isInteger(o.seatIndex) && o.seatIndex > 0
  );
  if (seated.length === 0) return <Description>Seat position {NOT_AVAILABLE_LABEL.toLowerCase()}</Description>;

  const rowTotal = Math.max(2, ...seated.map((o) => o.seatRow));
  const rowLayout = Math.max(2, ...seated.map((o) => o.seatIndex));
  const rows = Array.from({ length: rowTotal }, (_, rowIndex) => rowIndex + 1);
  const seats = Array.from({ length: rowLayout }, (_, seatIndex) => seatIndex + 1);

  const bySeat = new Map(seated.map((o) => [`${o.seatRow}-${o.seatIndex}`, o]));
  const summary = seated
    .map((o) => `${o.name || `Occupant ${o.index}`}: row ${o.seatRow}, seat ${o.seatIndex}`)
    .join("; ");

  return (
    <figure className="flex flex-col items-center gap-2">
      <Description>Front</Description>
      <div
        className="flex flex-col gap-2 p-3 rounded-2xl border"
        style={{ borderColor: "var(--via-color-border-secondary)" }}
        role="img"
        aria-label={summary}
      >
        {rows.map((r) => (
          <div key={r} className="flex gap-2">
            {seats.map((s) => {
              const occupant = bySeat.get(`${r}-${s}`);
              const isOccupied = Boolean(occupant);
              const label = occupant ? occupant.name || `Occupant ${occupant.index}` : null;
              return (
                <div
                  key={s}
                  title={isOccupied ? `${label}: row ${r}, seat ${s}` : `Row ${r}, seat ${s}`}
                  className="flex items-center justify-center rounded-lg border text-xs font-semibold"
                  style={{
                    width: SEAT_SIZE,
                    height: SEAT_SIZE,
                    borderColor: isOccupied ? OCCUPIED_COLOR : "var(--via-color-border-tertiary)",
                    backgroundColor: isOccupied ? OCCUPIED_COLOR : "transparent",
                    color: isOccupied ? "white" : "var(--via-color-icon-secondary)",
                  }}
                >
                  {isOccupied ? String(occupant.index) : ""}
                </div>
              );
            })}
          </div>
        ))}
      </div>
      <figcaption className="flex flex-col items-center gap-0.5">
        {seated.map((o) => (
          <Body key={o.index}>
            {o.index}. {o.name || `Occupant ${o.index}`}: row {o.seatRow}, seat {o.seatIndex}
          </Body>
        ))}
      </figcaption>
    </figure>
  );
}
