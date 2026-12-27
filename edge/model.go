// Package edge scores trade setups with a model trained on forced buying and selling,
// chart patterns, volume, open interest and trend. It paper trades only: it sends
// messages and keeps a record, and places no orders.
package edge

import (
	_ "embed"
	"encoding/json"
	"math"
)

//go:embed model.json
var modelJSON []byte

// Model is a set of small decision trees, trained on 2021-2022 Binance data.
type Model struct {
	Base      float64        `json:"base"`
	Models    int            `json:"models"` // the trees are several models, averaged
	AlertCut  float64        `json:"alertCut"`
	RecordCut float64        `json:"recordCut"`
	Trees     [][][7]float64 `json:"trees"` // feature, threshold, left, right, missing goes left, leaf, value
}

// LoadModel reads the built-in model.
func LoadModel() (*Model, error) {
	var m Model
	return &m, json.Unmarshal(modelJSON, &m)
}

// Score is the model's expected result for a setup, in multiples of the amount risked.
func (m *Model) Score(x []float64) float64 {
	sum := 0.0
	for _, tree := range m.Trees {
		n := tree[0]
		for n[5] == 0 {
			v := x[int(n[0])]
			left := v <= n[1]
			if math.IsNaN(v) {
				left = n[4] == 1
			}
			if left {
				n = tree[int(n[2])]
			} else {
				n = tree[int(n[3])]
			}
		}
		sum += n[6]
	}
	return m.Base + sum/float64(m.Models)
}
