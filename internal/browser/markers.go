package browser

import "strings"

const ActingMarker = `/* errata: acting */`

func IsActing(code string) bool { return strings.Contains(code, ActingMarker) }

const MissingMarker = "errata: nothing matched"

const CoveredMarker = "errata: covered by "

const SubmitsValue = "errata: submits "

const UnseenValue = "errata: not looked at"

const ShapeMarker = `/* errata: shape */`

func IsShapeProbe(code string) bool { return strings.Contains(code, ShapeMarker) }

const ReadBackMarker = `/* errata: readback */`

func IsReadBack(code string) bool { return strings.Contains(code, ReadBackMarker) }
