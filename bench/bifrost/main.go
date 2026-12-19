package main

import (
	"llmr.local/bench/bifrost/sdk"
	"llmr.local/internal/experiment"
)

func main() { experiment.Main(sdk.New) }
