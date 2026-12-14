package server

import "context"

type fixedIndex string

func (fixedIndex) Name() string { return "fixed" }

func (f fixedIndex) Search(context.Context, string) (string, error) { return string(f), nil }

const wildfireResults = `https://www.northlight.example — Northlight Labs — Operates the largest fleet of Earth-imaging satellites and resells imagery to government and commercial buyers. Wildfire and land-change monitoring is one of its named verticals.
https://www.altamira.example — Altamira Intelligence — Sells high-resolution Earth imagery and analytics to defence and civil agencies. Runs a disaster-response programme that ingests third-party fire data.
https://www.cartica.example — Cartica — Makes ArcGIS, the mapping platform most wildfire agencies run on. Buys and redistributes third-party geospatial layers.
https://photonspace.example — Photon Space — Builds and flies mission-specific satellite constellations, including a thermal fire-detection mission. Partners with data providers rather than collecting everything itself.
https://www.euclidlabs.example — Euclid Labs — Sells a geospatial analytics platform with an early-fire-detection product. Ingests thermal data from several satellite operators.
https://www.steeple.example — Steeple Global — Runs a constellation and sells data subscriptions, including weather products used in fire-risk modelling.
https://www.arcaclimate.example — Arca Climate — Underwrites climate risk and buys environmental data to price it. Wildfire exposure is a named line.
https://www.iberlux.example — Iberlux — A utility with wildfire exposure across its transmission network, and a published programme of buying remote-sensing data for vegetation and fire risk.
`
