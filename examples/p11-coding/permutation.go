//go:build ignore

// Synthetic draws for generate.py using the same PCG interface as the plan.
package main

import (
	"encoding/json"
	"math/rand/v2"
	"os"
)

func main() {
	var requests [][3]uint64
	if err := json.NewDecoder(os.Stdin).Decode(&requests); err != nil {
		panic(err)
	}
	var results [][]int
	for _, q := range requests {
		r := rand.New(rand.NewPCG(uint64(q[0]), uint64(q[1])))
		results = append(results, r.Perm(int(q[2])))
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		panic(err)
	}
}
