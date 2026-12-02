# Occupant Manager HTTP interface

Version 0.1 (draft), 2026-11-27

This document specifies the HTTP interface of the Occupant Manager server, which runs in the vehicle. It is written for
the developers of clients, such as the License Id Reader app running on a tablet.

Items marked **(proposed)** are choices made by the server side that are not yet confirmed. They are stable unless
you are told otherwise.

## 1. Overview

```
License Id Reader (tablet)  --HTTP/JSON-->  Occupant Manager  -->  state storage  -->  VISSR server
```

The client reads a driver's license or similar credential and tells the vehicle who is sitting where. The Occupant
Manager keeps data for up to five occupants. The client can:

| Action | Purpose |
|---|---|
| `set` | Register an occupant, or update a registered occupant. |
| `reset` | Remove all occupants, so that the next `set` starts again at the first occupant. |

More actions and more fields in `set` may be added later, see section 7.

## 2. Transport

| Item | Value |
|---|---|
| Protocol | HTTP/1.1, no TLS (see section 8) |
| Method | `POST` |
| Path | `/occupant` **(proposed)** |
| Default port | `8090` **(proposed)**, configurable on the server |
| Request header | `Content-Type: application/json` |
| Request body | One JSON object, UTF-8, max 4096 bytes |
| Response body | One JSON object, UTF-8, `Content-Type: application/json` |

The server address (IP address and port) is configuration in the client. There is no discovery.

Example URL: `http://192.168.1.50:8090/occupant`

## 3. Data format

Every value in every request and response is a JSON **string**, including values that represent integers. This
includes the elements of the `seat` array. A client must not send JSON numbers, booleans or `null`; such a request is
rejected with `invalid_value`.

### 3.1 `set` request

```json
{"action": "set", "licenseId": "D123-4567-8901", "name": "Jane Doe", "seat": ["1", "2"], "auth": "eyJhbGciOi..."}
```

| Field | Required | Type | Description |
|---|---|---|---|
| `action` | yes | string | Must be `"set"`. |
| `licenseId` | yes | string | Identifier read from the license, 1 to 64 characters. Used by the server to recognize the same occupant (section 4.1). |
| `name` | no | string | Occupant name, 0 to 128 characters, UTF-8. |
| `seat` | yes | array of two strings | `[row, position]`, the seat the occupant is sitting in, see below. |
| `auth` | no | string | Credential token for the occupant, 0 to 2048 characters. The Occupant tree describes it as a JWT (RFC 7519) with the occupant ID as the `sub` claim. The server stores it as is and does not validate it. |

`seat`:

- `seat[0]` is the seat **row**. Row `"1"` is the front row, and the number increases for each row towards the rear.
- `seat[1]` is the **position** in the row. Position `"1"` is the leftmost seat, and the number increases towards the
  right.
- Both are decimal integers without sign, leading zeros or whitespace, in the range `"1"` to `"255"`. Examples: `"1"`,
  `"12"`. Not accepted: `"0"`, `"01"`, `" 1"`, `"1.0"`, `"-1"`.
- The array must have exactly two elements.

An optional field that is omitted is treated as an empty string.

### 3.2 `reset` request

```json
{"action": "reset"}
```

No other fields are used. After a successful reset the server holds no occupants. The server erases the occupant name
and the license id of all occupants (sets them to the empty string). The seat and the token are not erased, they are
overwritten by the next `set` for the occupant.

### 3.3 Unknown fields

A client may send fields that are not defined in this document, for instance fields that the client already has but
that are not yet defined. The server **ignores** unknown fields and does not reject the request. A client must
likewise ignore unknown fields in responses.

### 3.4 Success response

HTTP status `200`:

```json
{"status": "ok", "action": "set", "occupant": "2"}
```

| Field | Description |
|---|---|
| `status` | `"ok"` |
| `action` | The action that was handled. |
| `occupant` | Only for `set`. The occupant number `"1"` to `"5"` that the data was stored as. |

Response for `reset`:

```json
{"status": "ok", "action": "reset"}
```

### 3.5 Error response

```json
{"status": "error", "error": "occupant_limit_reached", "message": "Five occupants are already registered"}
```

| Field | Description |
|---|---|
| `status` | `"error"` |
| `error` | Machine readable error code from the table below. A client should act on this field. |
| `message` | Human readable text, for logging only. May change without notice. |

| HTTP status | `error` | When |
|---|---|---|
| 400 | `invalid_json` | The body is not valid JSON, or not a JSON object. |
| 400 | `missing_field` | A required field is missing. |
| 400 | `invalid_value` | A field has the wrong type or format, is out of range, or is too long. The `message` names the field. |
| 400 | `unknown_action` | The `action` value is not supported. |
| 405 | `method_not_allowed` | The method is not `POST`. The response has the header `Allow: POST`. |
| 409 | `occupant_limit_reached` | Five occupants are already registered and the request is for a new occupant. A `reset` is needed. |
| 409 | `seat_conflict` | The `licenseId` is already registered, but the `seat` in the request is the seat of a different registered occupant. |
| 413 | `body_too_large` | The body is larger than 4096 bytes. |
| 415 | `unsupported_media_type` | `Content-Type` is not `application/json`. |
| 500 | `storage_error` | The server could not write to the state storage. The request may have been applied partially. |

A request path other than `/occupant` gets `404`. Responses for `404` and `405` also use the error format above.

## 4. Server behavior

### 4.1 Occupant numbering **(proposed)**

The server has five occupant slots, numbered 1 to 5. A `set` request is handled as follows, using the first rule that
applies:

1. A slot already holds the same `licenseId`: that slot is updated. If the `seat` in the request is the seat of a
   different slot, the request fails with `409 seat_conflict`, and nothing is changed.
2. A slot already holds the same `seat`: that slot is overwritten with the new occupant. The latest scan of a seat
   wins.
3. Otherwise the new occupant is stored in the lowest numbered free slot. Slots are filled in order 1, 2, 3, ... after
   a reset.
4. If all five slots are in use, the request fails with `409 occupant_limit_reached`.

A `set` always replaces the complete occupant record of the slot, so a field that is omitted ends up as an empty
string, it does not keep its old value.

Consequences for the client:

- Sending the same `set` request again is safe, it updates the same slot and does not use up a new one. A client can
  retry after a timeout without risk.
- To correct a seat, send a new `set` with the same `licenseId` and the correct `seat`.
- The occupant number is chosen by the server. The client has no influence on it, but it is returned in the response.

### 4.2 Request handling

- Requests are handled one at a time, in the order they are received.
- The server responds after the data has been written to the vehicle state storage. Normal response time is well below
  one second.
- All validation is done before anything is written. A request that fails with a `4xx` status changes nothing.
- A `reset` when no occupant is registered is not an error.

## 5. Client recommendations

- Wait for the response to a request before sending the next one.
- Use a request timeout of about 5 seconds. On timeout or a connection error, retry the same request, which is safe
  for both actions.
- Do not retry a `4xx` response unchanged, it will fail again.
- On `409 occupant_limit_reached`, tell the operator that a reset is needed. Do not send `reset` automatically, as it
  removes everyone.
- Send the occupants of the vehicle with a `set` per occupant. Send a `reset` first, if the previous occupants shall
  not remain.
- Log the HTTP status and the `error` code of failed requests.

## 6. Examples

Register the driver (front row, leftmost seat):

```
curl -i -X POST http://192.168.1.50:8090/occupant \
  -H "Content-Type: application/json" \
  -d '{"action":"set","licenseId":"D123-4567-8901","name":"Jane Doe","seat":["1","1"],"auth":"eyJhbGciOiJIUzI1NiJ9.e30.abc"}'
```

```
HTTP/1.1 200 OK
Content-Type: application/json

{"status":"ok","action":"set","occupant":"1"}
```

Register a passenger (second row, middle seat of three):

```
curl -i -X POST http://192.168.1.50:8090/occupant \
  -H "Content-Type: application/json" \
  -d '{"action":"set","licenseId":"D987-6543-2109","name":"John Roe","seat":["2","2"],"auth":"eyJhbGciOiJIUzI1NiJ9.e30.def"}'
```

```
{"status":"ok","action":"set","occupant":"2"}
```

Reset:

```
curl -i -X POST http://192.168.1.50:8090/occupant \
  -H "Content-Type: application/json" \
  -d '{"action":"reset"}'
```

```
{"status":"ok","action":"reset"}
```

Seat given as numbers instead of strings:

```
-d '{"action":"set","licenseId":"D1","name":"Jane Doe","seat":[1,1],"auth":""}'
```

```
HTTP/1.1 400 Bad Request

{"status":"error","error":"invalid_value","message":"seat[0] must be a string"}
```

Missing `licenseId`:

```
-d '{"action":"set","name":"Jane Doe","seat":["1","1"]}'
```

```
HTTP/1.1 400 Bad Request

{"status":"error","error":"missing_field","message":"licenseId is required"}
```

Sixth occupant:

```
HTTP/1.1 409 Conflict

{"status":"error","error":"occupant_limit_reached","message":"Five occupants are already registered"}
```

## 7. Extending the interface

- New actions are added with new `action` values. A server that does not know an action responds with `400
  unknown_action`.
- New `set` fields are added as optional strings, and a client that does not send them keeps working. The names and
  limits of new fields are added to the table in section 3.1. Fields that hold lists use arrays of strings, as `seat`
  does.
- A change that breaks existing clients will get a new path, such as `/v2/occupant`. The current interface stays
  available until all clients have moved.

## 8. Security and privacy

- The interface has no authentication and no encryption. It is intended for a closed demo network, where the tablet
  and the vehicle computer are the only devices. Do not expose the port on a public network.
- `licenseId` and `name` are personal data. Use fictitious data for demos in public.
- The server does not write the `auth` value to its log.

## 9. Mapping to the vehicle data points (informative)

Clients do not need this section. The data of the occupant in slot X (1 to 5) is written to the state storage, where
it is available in the tree `OccupantX` of the VISS interface of the vehicle server.

| Request | Data point |
|---|---|
| `licenseId` | `OccupantX.Identification.LicenseId` |
| `name` | `OccupantX.Identification.Name` |
| `seat[0]` | `OccupantX.Position.SeatPosition.Row` |
| `seat[1]` | `OccupantX.Position.SeatPosition.Index` |
| `auth` | `OccupantX.Credentials.Token` |

The number of registered occupants is kept in `Vehicle.Occupant.Count`. It is 0 after a `reset` and after startup,
and it is updated when a `set` uses a new slot.

## 10. JSON schema of the `set` request (informative)

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "required": ["action", "licenseId", "seat"],
  "properties": {
    "action":    {"const": "set"},
    "licenseId": {"type": "string", "minLength": 1, "maxLength": 64},
    "name":      {"type": "string", "maxLength": 128},
    "seat": {
      "type": "array",
      "minItems": 2,
      "maxItems": 2,
      "items": {"type": "string", "pattern": "^[1-9][0-9]*$"}
    },
    "auth":      {"type": "string", "maxLength": 2048}
  },
  "additionalProperties": true
}
```

The schema does not express the range `"1"` to `"255"` of the seat elements.

## 11. Change history

| Version | Date | Change |
|---|---|---|
| 0.1 | 2026-11-27 | First draft. |
