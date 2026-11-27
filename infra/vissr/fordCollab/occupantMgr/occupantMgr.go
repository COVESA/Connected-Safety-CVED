/**
* (C) 2026 Ford Motor Company
*
* All files and artifacts in the repository at https://github.com/covesa/Connected-Safety-CVED
* are licensed under the provisions of the license provided by the LICENSE file in this repository.
*
**/

package main

type OccupantData struct{
	API string
	Vehicle string
}

var occupantData = []OccupantData{  // the root node Occupant must e updated to OccupantX where X = [1..5]
					{"licenseId", "Occupant.Identification.LicenseId"},
					{"name", "Occupant.Identification.Name"},
					{"seat.Row", "Occupant.Position.SeatPosition.Row"}, // first element in seat array
					{"seat.Index", "Occupant.Position.SeatPosition.Index"},  // second element in seat array
					{"auth", "Occupant.Credentials.Token"},
				 }

func main() {
}
