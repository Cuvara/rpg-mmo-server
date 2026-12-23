module github.com/duycuong/rpg-mmo/nakama

go 1.26.5

require (
	github.com/alicebob/miniredis/v2 v2.38.0
	github.com/duycuong/rpg-mmo/shared v0.0.0
	github.com/heroiclabs/nakama-common v1.47.0
	google.golang.org/protobuf v1.36.11
)

require github.com/yuin/gopher-lua v1.1.1 // indirect

replace github.com/duycuong/rpg-mmo/shared => ../shared
