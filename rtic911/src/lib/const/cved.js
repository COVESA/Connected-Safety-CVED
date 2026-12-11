// CVED v0.3.1 signals shown by the RTIC 911 dashboard.
const CVED_INCIDENT = "CVED.AutomatedCrashNotification.CrashIncident";
const CVED_TIME_SERIES = `${CVED_INCIDENT}.CrashVehicle.CrashPulse.TimeSeries`;

export const MAX_OCCUPANTS = 5;

export const CVED_PATHS = {
  incidentId: `${CVED_INCIDENT}.IncidentID`,
  plateNumber: `${CVED_INCIDENT}.CrashVehicle.Registration.PlateNumber`,
  vin: `${CVED_INCIDENT}.CrashVehicle.VIN`,
  occupantCount: `${CVED_INCIDENT}.Occupants.NumOfOccupants`,
  latitude: `${CVED_INCIDENT}.Location.Latitude`,
  longitude: `${CVED_INCIDENT}.Location.Longitude`,
  incidentDateTime: `${CVED_INCIDENT}.IncidentDateTime`,
};

export function occupantPaths(index) {
  const base = `${CVED_INCIDENT}.Occupants.Occupant${index}.CrashPersonRole`;
  return {
    licenseId: `${base}.Person.DriverLicense.DriverLicenseID`,
    name: `${base}.Person.PersonFullName`,
    seatRow: `${base}.Person.Seat.Row`,
    seatIndex: `${base}.Person.Seat.Index`,
    claim: `${base}.Claim`,
  };
}

// Extracts occupant records (Occupant1..Occupant5) present in the alert's signals.
export function extractOccupants(signals = {}) {
  const occupants = [];
  for (let index = 1; index <= MAX_OCCUPANTS; index++) {
    const paths = occupantPaths(index);
    const occupant = {
      index,
      name: signals[paths.name] ?? null,
      licenseId: signals[paths.licenseId] ?? null,
      seatRow: signals[paths.seatRow] ?? null,
      seatIndex: signals[paths.seatIndex] ?? null,
      claim: signals[paths.claim] ?? null,
    };
    const hasData = [occupant.name, occupant.licenseId, occupant.seatRow, occupant.seatIndex, occupant.claim].some(
      (value) => value !== null && value !== undefined && value !== ""
    );
    if (hasData) occupants.push(occupant);
  }
  return occupants;
}

// Sent in the first, critical message.
export const INCIDENT_FIELDS = [
  { label: "Incident ID", path: CVED_PATHS.incidentId },
  { label: "License plate", path: CVED_PATHS.plateNumber },
  { label: "VIN", path: CVED_PATHS.vin },
  { label: "Occupants", path: CVED_PATHS.occupantCount },
  { label: "Latitude", path: CVED_PATHS.latitude, decimals: 5 },
  { label: "Longitude", path: CVED_PATHS.longitude, decimals: 5 },
];

// The last values before the crash, oldest first (sent in the second, contextual message).
export const TIME_SERIES = [
  { label: "Speed", path: `${CVED_TIME_SERIES}.Speed`, unit: "km/h" },
  { label: "Longitudinal acceleration", path: `${CVED_TIME_SERIES}.Acceleration.Longitudinal`, unit: "m/s²" },
  { label: "Roll rate", path: `${CVED_TIME_SERIES}.AngularVelocity.Roll`, unit: "°/s" },
];

export const NOT_AVAILABLE_LABEL = "Not available";

export const ALERT_POLL_INTERVAL_MS = 2000;
