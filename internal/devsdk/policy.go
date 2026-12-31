package devsdk

import (
	"crypto/sha256"
	"fmt"

	"golang.org/x/mod/semver"
)

const (
	// FloorVersion is the lowest released plugin SDK a published build may use:
	// the SDK this controller is itself pinned to. A published SDK is a released
	// tag at or above it; older releases and pseudo-versions are not supported and
	// never converted. TestFloorMatchesTheControllerPin fails when the
	// controller's own pin moves, so raising the floor is always a deliberate edit
	// of this constant.
	FloorVersion = "v0.89.0"

	// minimumFloor is the lowest value FloorVersion may ever take: the first
	// release with reviewed state-root isolation behavior. A drifting pin can
	// raise the floor, never lower it: TestFloorNeverDropsBelowTheReviewedMinimum
	// fails when FloorVersion falls below it, even if go.mod fell with it.
	minimumFloor = "v0.17.0"

	// Capability names the SDK's per-profile state-root isolation contract. A
	// published module must provide it, observed in its verified bytes.
	Capability = "state-root-v1"
)

// reviewedReleases is the append-only table of released plugin SDK tuples this
// controller anchors published builds to. A consumer's own go.sum is branch
// content: a branch could record any checksums for any version, and the module
// cache's bytes would then "verify" against them. A tuple the controller itself
// knows cannot self-attest: the checksums a branch records must equal these rows
// exactly, so the bytes that are hashed in place are the bytes that were reviewed.
//
// Rows are only ever appended, one per reviewed released tag. Older rows remain
// as review history when FloorVersion advances; admission still rejects them.
// A new tag is added with the pin bump that adopts it, or ahead of it.
// TestReviewedReleasesCoverTheControllerPin checks the pinned release's tuple.
//
// The table also subsumes retraction: a retracted release is simply never added,
// and a published build never needs `go list -retracted`, which would need the
// network. Verifying releases beyond this table against the Go checksum database
// (sumdb) is not implemented. It is how a future extension would verify a release
// the controller has not reviewed, with the caveat that GOPRIVATE and GONOSUMDB
// commonly bypass sumdb for github.com/omniviewdev/*, so it could not be the only
// anchor.
var reviewedReleases = []Published{
	{
		Module: Module, Version: "v0.17.0",
		ModuleSum: "h1:y+On5xnaevx96M744EQrwuMDdB37bjhdfhWMUpfU6xI=",
		GoModSum:  "h1:FFxi7m1H27zsC3VwMZ6Z9zVrwIytVTAkRjLT5cpv0G4=",
	},
	{
		Module: Module, Version: "v0.18.0",
		ModuleSum: "h1:DLcNbTghtD/Jc2knt+vBJAj+mJRTpuEgHx1lUOdqnso=",
		GoModSum:  "h1:7ZjIDHv7L0YEHsy3Ld2CHKGr/HHTNY4wUrzVyfYRR8E=",
	},
	{
		Module: Module, Version: "v0.19.0",
		ModuleSum: "h1:w5lSd2bxwzlUSoePiIVjocwcC/d8LDPxeHbUlD9k+4E=",
		GoModSum:  "h1:7ZjIDHv7L0YEHsy3Ld2CHKGr/HHTNY4wUrzVyfYRR8E=",
	},
	{
		Module: Module, Version: "v0.19.2",
		ModuleSum: "h1:ICMYJwjGttuM+UJ3w+s+bN2PeoBYEpHxM6Za37m0Z9s=",
		GoModSum:  "h1:7ZjIDHv7L0YEHsy3Ld2CHKGr/HHTNY4wUrzVyfYRR8E=",
	},
	{
		Module: Module, Version: "v0.19.3",
		ModuleSum: "h1:6Y3ut87FraEeB+bvTL4/AT4VCxsFLKtZJSeAOnHeCfc=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.20.0",
		ModuleSum: "h1:xbs/m6NM8WRApc2qKpW221+G5kaiYSRIczPkIOnJbjw=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.21.0",
		ModuleSum: "h1:/w9VYbrsbVHFhObAooi0UW7pYSP1CUBxMOloKZLH5tU=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.22.0",
		ModuleSum: "h1:jfutXTmy7tksyJiB3sb7jp0Kja3PcmSRXL4a9SOKuxg=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.22.1",
		ModuleSum: "h1:bRg6mPfIkccKYqNlyrDrQLoZSypzI9e20aaEE8T+CQ0=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.23.0",
		ModuleSum: "h1:VG9cWxXZ1vaOjP3qYbg04gaKK7jkUqTBuiVajnf1yXU=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.24.0",
		ModuleSum: "h1:aZUdVJdAxdgTtI07OjkDiw8a5QYpOLwYOBAfiM+XGt8=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.25.0",
		ModuleSum: "h1:UYRguJRVWma6g+5Ub1juVio4Xmyrdri0O+dVuJYeTEE=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.26.0",
		ModuleSum: "h1:+QL1PQC/+f1lCxzPr7osPKu+VFEbxyc4jt3qbHEtW6s=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.28.0",
		ModuleSum: "h1:RepSD/XyRd4fcYrklMH6Dxp2q1crBJET8ErP6Vg2qfk=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.29.0",
		ModuleSum: "h1:Il19quCzYo9eV9C5ly1vciRvV+5MOqPiXnR90FyUYm8=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.30.0",
		ModuleSum: "h1:XS5B7tjWLK9fL3W7Exz6EqpWU8YhCiO71kZ0fJNBDZk=",
		GoModSum:  "h1:4y3rIPpRzF3N1SvC73cjJX1jcp+cnJ4dikaXuKlZs7E=",
	},
	{
		Module: Module, Version: "v0.31.0",
		ModuleSum: "h1:966cfSpUVonYChXgyoEEN6UmBGviaCFG/+cn3IzwgME=",
		GoModSum:  "h1:uyjNU8KLGFQXxUEokSBWb1AEI5MOvur2yTspqfV4ubo=",
	},
	{
		Module: Module, Version: "v0.32.0",
		ModuleSum: "h1:tDP9MNpjzsfQ8nXY/EYf5LWX5Mck+oUjei/4jPvADUo=",
		GoModSum:  "h1:uyjNU8KLGFQXxUEokSBWb1AEI5MOvur2yTspqfV4ubo=",
	},
	{
		Module: Module, Version: "v0.33.0",
		ModuleSum: "h1:LrnydB97/0XiwcUDaPtPlVXDkGeyo+zvogKQbvGrkgQ=",
		GoModSum:  "h1:uyjNU8KLGFQXxUEokSBWb1AEI5MOvur2yTspqfV4ubo=",
	},
	{
		Module: Module, Version: "v0.34.0",
		ModuleSum: "h1:gckx+rDsJbAosdMTUKmKZ3HF4As4la7RUJHRCAAl/50=",
		GoModSum:  "h1:uyjNU8KLGFQXxUEokSBWb1AEI5MOvur2yTspqfV4ubo=",
	},
	{
		Module: Module, Version: "v0.35.0",
		ModuleSum: "h1:QoeHWeGbWnmqm0Poo8x+9b8VfolbARKOwqB+ILo293M=",
		GoModSum:  "h1:uyjNU8KLGFQXxUEokSBWb1AEI5MOvur2yTspqfV4ubo=",
	},
	{
		Module: Module, Version: "v0.36.0",
		ModuleSum: "h1:lNDANK6a70zo67rr8+LsROguhUtjKXKIVrhItT6gXM4=",
		GoModSum:  "h1:uyjNU8KLGFQXxUEokSBWb1AEI5MOvur2yTspqfV4ubo=",
	},
	{
		Module: Module, Version: "v0.37.0",
		ModuleSum: "h1:xw7DOkb2hqAvX0VN9JxWk2hK7q0TEDpq5M2o9ueoCzo=",
		GoModSum:  "h1:Le5yOdQSmdiLNxKIiCF+0ezQ/jQFMpG/qS2YAgxMz+o=",
	},
	{
		Module: Module, Version: "v0.38.0",
		ModuleSum: "h1:JwXx34XWs1km42if9tWMh2IdkLv2nlden0y9elFq0o4=",
		GoModSum:  "h1:Le5yOdQSmdiLNxKIiCF+0ezQ/jQFMpG/qS2YAgxMz+o=",
	},
	{
		Module: Module, Version: "v0.39.0",
		ModuleSum: "h1:Z0bTSGGAiP/CJzGp5J0LK/eC71yw0x1GC3G3mqp75zk=",
		GoModSum:  "h1:xm0jNHmldR4YXBviM9NU8yJpSUtImkehHH7DU+9tn10=",
	},
	{
		Module: Module, Version: "v0.40.0",
		ModuleSum: "h1:J/ZRV55ZxEeaeX01pmDjGaqjVtqL4dwZSO5T4OiS1QY=",
		GoModSum:  "h1:xm0jNHmldR4YXBviM9NU8yJpSUtImkehHH7DU+9tn10=",
	},
	{
		Module: Module, Version: "v0.41.0",
		ModuleSum: "h1:G3srzLiDQnPoT+LKjKFDExI6HJ2ONrFdR3GwpPYG69E=",
		GoModSum:  "h1:xm0jNHmldR4YXBviM9NU8yJpSUtImkehHH7DU+9tn10=",
	},
	{
		Module: Module, Version: "v0.42.0",
		ModuleSum: "h1:bUSbtYxyXDPA7DrKZtmIlqgauAFodWWE5tgFNnHUHZ4=",
		GoModSum:  "h1:xm0jNHmldR4YXBviM9NU8yJpSUtImkehHH7DU+9tn10=",
	},
	{
		Module: Module, Version: "v0.43.0",
		ModuleSum: "h1:S7g0TB2P8ErRvQUaGq/miPsZaCigci1s84nOJIlujAg=",
		GoModSum:  "h1:xm0jNHmldR4YXBviM9NU8yJpSUtImkehHH7DU+9tn10=",
	},
	{
		Module: Module, Version: "v0.44.0",
		ModuleSum: "h1:V63ja8d39RHxsuG0JEjhiYYrIbSiCN/CAa8tTmkuc/I=",
		GoModSum:  "h1:xm0jNHmldR4YXBviM9NU8yJpSUtImkehHH7DU+9tn10=",
	},
	{
		Module: Module, Version: "v0.45.0",
		ModuleSum: "h1:1uF/SI24L4jQeFsyMNKfdlVo7QDNBpfdP3vcr6mYIlU=",
		GoModSum:  "h1:xm0jNHmldR4YXBviM9NU8yJpSUtImkehHH7DU+9tn10=",
	},
	{
		Module: Module, Version: "v0.46.0",
		ModuleSum: "h1:uYcLHlYMGBKAYG6t7EW4Ix1iiAUBJ5c9N6OVD2eA6oA=",
		GoModSum:  "h1:v0DFasuRqy8IW+lfdJD+DJy3wISRIe2eZT4lIT8Haoc=",
	},
	{
		Module: Module, Version: "v0.46.1",
		ModuleSum: "h1:4T39i6i3TUGH5ZhJz8FxGkPnjhAa5OhJYdlHVfEm2N4=",
		GoModSum:  "h1:v0DFasuRqy8IW+lfdJD+DJy3wISRIe2eZT4lIT8Haoc=",
	},
	{
		Module: Module, Version: "v0.47.0",
		ModuleSum: "h1:foh4KfvO3ByXDJ36cAYcc5E0eLKf6vZU7KJRAXSyou4=",
		GoModSum:  "h1:v0DFasuRqy8IW+lfdJD+DJy3wISRIe2eZT4lIT8Haoc=",
	},
	{
		Module: Module, Version: "v0.48.0",
		ModuleSum: "h1:CxYwvX1a0xU30FlurxNRtgdtxdIneQ03s64i4FH9ewM=",
		GoModSum:  "h1:xlWfxFjasBkt6HEczvCfH4vKVKHzF8dvdHt3FGNl7v4=",
	},
	{
		Module: Module, Version: "v0.49.0",
		ModuleSum: "h1:h7A36U4aCnToexzU6iPCSGSt2Df+2GBl5nYt/Stw/7Y=",
		GoModSum:  "h1:QyTzMuXTg84GYTXLADQYQCCmE3vUNHPRNa1f8tgL7BI=",
	},
	{
		Module: Module, Version: "v0.50.0",
		ModuleSum: "h1:wx5HdfEGSx3gyCaDVrqUXnuq6vfLgU3eW9jLyTG6SFo=",
		GoModSum:  "h1:QyTzMuXTg84GYTXLADQYQCCmE3vUNHPRNa1f8tgL7BI=",
	},
	{
		Module: Module, Version: "v0.51.0",
		ModuleSum: "h1:+HQaI3G5EKBtCPnho88O8Oagij+oDpWtmtjwrr0S9VU=",
		GoModSum:  "h1:QyTzMuXTg84GYTXLADQYQCCmE3vUNHPRNa1f8tgL7BI=",
	},
	{
		Module: Module, Version: "v0.52.0",
		ModuleSum: "h1:BAx4x11t8lkG4Bte4lN4i82odXIksuxrCOGaYJAaYq8=",
		GoModSum:  "h1:bMGh15r61YQ8kujWh4/t1ZavXNEwZLLyMzgq71zI6bc=",
	},
	{
		Module: Module, Version: "v0.53.0",
		ModuleSum: "h1:/Vl3hc9IoFSvXjJOhxfXdk1KohA7hQwkOizAIJIIu6s=",
		GoModSum:  "h1:bMGh15r61YQ8kujWh4/t1ZavXNEwZLLyMzgq71zI6bc=",
	},
	{
		Module: Module, Version: "v0.54.0",
		ModuleSum: "h1:QPmf2I/Q++Zbzee8UY6hcRxvb24yvTt9avSIMmMpu9I=",
		GoModSum:  "h1:bMGh15r61YQ8kujWh4/t1ZavXNEwZLLyMzgq71zI6bc=",
	},
	{
		Module: Module, Version: "v0.55.0",
		ModuleSum: "h1:g9qse2/t/NZko0dIo+r/pP1EZwADV8HTp9t3t0oONc4=",
		GoModSum:  "h1:bMGh15r61YQ8kujWh4/t1ZavXNEwZLLyMzgq71zI6bc=",
	},
	{
		Module: Module, Version: "v0.55.1",
		ModuleSum: "h1:tz+aHckWxd9ncUjk1i3rVntDZGNvu+e77U4UstywXaM=",
		GoModSum:  "h1:M7n6xmd4pS7kjn1dmodu5vZ6Tl9EdS6E7jzE9Ur6E7U=",
	},
	{
		Module: Module, Version: "v0.55.2",
		ModuleSum: "h1:/RUQK9r4ssPLe5kfRVo/tEefTMq+JPD23h8ng1/G7lY=",
		GoModSum:  "h1:M7n6xmd4pS7kjn1dmodu5vZ6Tl9EdS6E7jzE9Ur6E7U=",
	},
	{
		Module: Module, Version: "v0.57.0",
		ModuleSum: "h1:5tFci55LX9NuST9D/K4cQFjPQdayzImyGB0byWzB/8E=",
		GoModSum:  "h1:M7n6xmd4pS7kjn1dmodu5vZ6Tl9EdS6E7jzE9Ur6E7U=",
	},
	{
		Module: Module, Version: "v0.58.0",
		ModuleSum: "h1:Ym1JPnfs4c2tvcoAUv/m+m76THzbFza4QbAvx3wndm0=",
		GoModSum:  "h1:M7n6xmd4pS7kjn1dmodu5vZ6Tl9EdS6E7jzE9Ur6E7U=",
	},
	{
		Module: Module, Version: "v0.59.0",
		ModuleSum: "h1:vxVG28ZRAKTZv9dc4xAXhUq2f4S29pBEO5yy4vrVGXE=",
		GoModSum:  "h1:M7n6xmd4pS7kjn1dmodu5vZ6Tl9EdS6E7jzE9Ur6E7U=",
	},
	{
		Module: Module, Version: "v0.60.0",
		ModuleSum: "h1:TW+D1XC7TkxRrrOXzWdkx8Y79oapUao2sy56PzzAuy8=",
		GoModSum:  "h1:M7n6xmd4pS7kjn1dmodu5vZ6Tl9EdS6E7jzE9Ur6E7U=",
	},
	{
		Module: Module, Version: "v0.61.0",
		ModuleSum: "h1:dffpq09fGDbx7/VqQ41rV+iCCYbSRq2aAA2OqSvlYpw=",
		GoModSum:  "h1:M7n6xmd4pS7kjn1dmodu5vZ6Tl9EdS6E7jzE9Ur6E7U=",
	},
	{
		Module: Module, Version: "v0.62.0",
		ModuleSum: "h1:6sCoNiZZM0KalRYoKNwhBpWDeML9FgRxU31yqvSYGfw=",
		GoModSum:  "h1:tq6QQtWjus4rd5IcxbsT7R12qGipatYPsKlNDnHlrrQ=",
	},
	{
		Module: Module, Version: "v0.63.0",
		ModuleSum: "h1:J4Zw3FLYVBQnBHzBMjsbdw74+mllaZVGiSZDuphIT0E=",
		GoModSum:  "h1:tq6QQtWjus4rd5IcxbsT7R12qGipatYPsKlNDnHlrrQ=",
	},
	{
		Module: Module, Version: "v0.64.0",
		ModuleSum: "h1:3rP2sHDYOVhff9L046M3AwJWj9CwEbJs7d976zu9obs=",
		GoModSum:  "h1:tq6QQtWjus4rd5IcxbsT7R12qGipatYPsKlNDnHlrrQ=",
	},
	{
		Module: Module, Version: "v0.65.0",
		ModuleSum: "h1:AIfH+ySlfqiGfqCdZGpV6coXR2C9toIbN0J/xFSBj40=",
		GoModSum:  "h1:tq6QQtWjus4rd5IcxbsT7R12qGipatYPsKlNDnHlrrQ=",
	},
	{
		Module: Module, Version: "v0.66.0",
		ModuleSum: "h1:FjeD+vQjH82JHpQN2CxX1cmcUA04VNoC+2P9p+5um6I=",
		GoModSum:  "h1:tq6QQtWjus4rd5IcxbsT7R12qGipatYPsKlNDnHlrrQ=",
	},
	{
		Module: Module, Version: "v0.67.0",
		ModuleSum: "h1:S1gszuiHSGiF644MQAPdOYW6Gii1acIRQNStxA19KPA=",
		GoModSum:  "h1:tq6QQtWjus4rd5IcxbsT7R12qGipatYPsKlNDnHlrrQ=",
	},
	{
		Module: Module, Version: "v0.68.0",
		ModuleSum: "h1:uMIAwrlucIMbbcH0WZfKRxbtlwe9WfFFkOSju0gxGx4=",
		GoModSum:  "h1:tq6QQtWjus4rd5IcxbsT7R12qGipatYPsKlNDnHlrrQ=",
	},
	{
		Module: Module, Version: "v0.69.0",
		ModuleSum: "h1:CMdcFeXsZdnM2F/dOficcS7EY0n9dWpgIHMhcsBCRt8=",
		GoModSum:  "h1:tq6QQtWjus4rd5IcxbsT7R12qGipatYPsKlNDnHlrrQ=",
	},
	{
		Module: Module, Version: "v0.70.0",
		ModuleSum: "h1:m9DWdE09j2PsPDszUv3/Z94FzzGcJx4D6nT5EUArx24=",
		GoModSum:  "h1:0UEI2bhZVhLTP6OeyTNYXh8kTxlHCVomiYkvYlBsmOE=",
	},
	{
		Module: Module, Version: "v0.71.0",
		ModuleSum: "h1:fs+VQj6gbSaGt1TajVFFEqJPpZ7gVkfndoneIX5dz1E=",
		GoModSum:  "h1:0UEI2bhZVhLTP6OeyTNYXh8kTxlHCVomiYkvYlBsmOE=",
	},
	{
		Module: Module, Version: "v0.72.0",
		ModuleSum: "h1:SAr50+jjzG9U+KhSYt5N0/BhNPNxO65gSF0oX/4noAE=",
		GoModSum:  "h1:0UEI2bhZVhLTP6OeyTNYXh8kTxlHCVomiYkvYlBsmOE=",
	},
	{
		Module: Module, Version: "v0.72.1",
		ModuleSum: "h1:jV+f4a2fHPzaY8S+SiN4M/7U9/zR7WVxigBr0ql3fvY=",
		GoModSum:  "h1:0UEI2bhZVhLTP6OeyTNYXh8kTxlHCVomiYkvYlBsmOE=",
	},
	{
		Module: Module, Version: "v0.73.0",
		ModuleSum: "h1:Wv2yQU0Mi8gj07RA5l69AOvqkAhN6b4h9pZjlGmwJaM=",
		GoModSum:  "h1:0UEI2bhZVhLTP6OeyTNYXh8kTxlHCVomiYkvYlBsmOE=",
	},
	{
		Module: Module, Version: "v0.74.0",
		ModuleSum: "h1:w4aRqrVICADUmUcV0acLjMxo7jrJ0Wv3ukDBRRqAZ0U=",
		GoModSum:  "h1:0UEI2bhZVhLTP6OeyTNYXh8kTxlHCVomiYkvYlBsmOE=",
	},
	{
		Module: Module, Version: "v0.75.0",
		ModuleSum: "h1:TazIyhZqXu3setuLdeVS7EiaXISvnRyPgOmQ8ZDTkgY=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.76.0",
		ModuleSum: "h1:wxUA7BvMy++g5a0h7Sm/BIubR38c4puf9I+JnSL/pQw=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.77.0",
		ModuleSum: "h1:hZPuzOknrYJu/mKr037e9OOAFLTflmwGcTQGRcTIIDI=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.78.0",
		ModuleSum: "h1:58S30pL0yfmFxZvyUdZ8zOIL34HuCIDme/C28YR8h9k=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.79.0",
		ModuleSum: "h1:UU/kJKwGwzUDoazjt6a43i6uanb79fd1V//girQomDw=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.80.0",
		ModuleSum: "h1:bjmLQgRnfUIeACimp9RrM67SSfp8FcfEPNV2+Ge78Ds=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.80.1",
		ModuleSum: "h1:m893TmFIaewDcRPSsHSV4gC0SIJ+51z49ApJPfkHDjY=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.81.0",
		ModuleSum: "h1:3myZNCiGAb9QwprECMYrXslq6ujP1GN6eNNFW6zp+qQ=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.81.1",
		ModuleSum: "h1:VgjkXk004iKcdLQhR9gMXP1ZGN5mrhGLWB9YZQz53c0=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.82.0",
		ModuleSum: "h1:Fq4SXnoj8WZMF10iNJUclMb3iVzRNL5RW/xO7a6aJVM=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.83.0",
		ModuleSum: "h1:9ikIal++OdR/Z5Ozmkhx9FXLBuVFq5oRJ8yo0g3pnu0=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.84.0",
		ModuleSum: "h1:FbgjKzWDOFpPyBBq/Qw1ZJMR3Nr9Oj3LErj4E4Oj7d4=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.85.0",
		ModuleSum: "h1:9iYPLyL4/Lk+MNVNpdnwFpAD9QVqOnd8UmzUh6z/Jpw=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.86.0",
		ModuleSum: "h1:hsqAlA4Qswk3Z5gugUgOVD8JxtZv1GvPYMhYMiFbqvs=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.88.0",
		ModuleSum: "h1:EQL/TWd6nKQEEmwRCeQKmJYzK+0Td3epjID6AvmOOBQ=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
	{
		Module: Module, Version: "v0.89.0",
		ModuleSum: "h1:+mVhsCmkQAAFYNcI01IuxSoseN67MsAXmHigVYIc2Vg=",
		GoModSum:  "h1:Mgze3Y2TJfnRBS6WFcb8FYItvQCglhhx0PIttuXxQ78=",
	},
}

// ReviewedReleases returns a copy of the append-only table of reviewed releases.
func ReviewedReleases() []Published { return append([]Published(nil), reviewedReleases...) }

// ReleasePolicy is the policy production uses: it admits a published identity
// exactly when it is a released tag at or above FloorVersion whose module and
// go.mod checksums equal the reviewed row for that version. It is a constructor
// value, never read from the environment or a global.
//
// What an admitted, verified identity means is stated on the package: the bytes
// hash to checksums this controller reviewed, the module provides Capability,
// and the compiled binary names exactly that version and sum. It does not mean
// the SDK's behavior was reviewed for safety or sandboxing.
func ReleasePolicy() Policy { return NewReleasePolicy(FloorVersion, reviewedReleases...) }

// NewReleasePolicy is ReleasePolicy for a caller-supplied floor and table of
// reviewed releases. Production passes the compiled-in ones through
// ReleasePolicy; tests that serve synthetic releases name them here, through the
// same constructors that inject every other policy.
func NewReleasePolicy(floor string, reviewed ...Published) Policy {
	known := make(map[string]Published, len(reviewed))
	for _, release := range reviewed {
		known[release.Version] = release
	}
	return NewPolicy(func(published Published) error { return admitRelease(floor, known, published) })
}

// PolicyFingerprint identifies the compiled admission inputs, not a grant of trust.
func PolicyFingerprint() string {
	h := sha256.New()
	fmt.Fprintln(h, Module, Capability, FloorVersion)
	for _, row := range reviewedReleases {
		fmt.Fprintln(h, row.Module, row.Version, row.ModuleSum, row.GoModSum)
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil))
}

// Keep the remedy on the policy error: artifact readers also use Admit directly.
type policyRefusalError struct {
	reason  string
	message string
}

func (r *policyRefusalError) Error() string { return r.message }

const investigateSDK = "Stop and investigate the SDK provenance and controller policy; do not bypass verification."

func admitRelease(floor string, known map[string]Published, published Published) error {
	if semver.Prerelease(published.Version) != "" || semver.Build(published.Version) != "" {
		return &policyRefusalError{"not_released", published.Version + " is not a released tag (pseudo-versions and prereleases are not supported). Select a reviewed release at or above " + floor + " or deliberately select trusted plugin-sdk source."}
	}
	if semver.Compare(published.Version, floor) < 0 {
		message := fmt.Sprintf("%s is below the accepted floor %s (older releases are not supported). ", published.Version, floor)
		if _, reviewed := known[floor]; reviewed {
			message += fmt.Sprintf("In the consuming repository run `go get %s@%s && go mod tidy`, then review the diff and rebuild.", Module, floor)
		} else {
			message += investigateSDK
		}
		return &policyRefusalError{"below_floor", message}
	}
	reviewed, ok := known[published.Version]
	if !ok {
		return &policyRefusalError{"unreviewed", published.Version + " is not a release this controller has reviewed. In a trusted host checkout that adopts this release, rebuild the controller with `GOWORK=off task --silent dev:cli:build` and use the printed immutable executable path for subsequent commands."}
	}
	if reviewed != published {
		return &policyRefusalError{"checksum_mismatch", published.Version + " records module checksums that differ from the reviewed release (a branch's go.sum cannot attest its own SDK). " + investigateSDK}
	}
	return nil
}
