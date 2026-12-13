package main

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"sort"
)

// An attempt is a redacted measurement from a site-state grader. Never accept
// model prose, page text, screenshots or an unpaired subset as a scorecard.
type attempt struct {
	Task, Route, Model, Budget, Variant, Outcome string
	Repeat                                       int
	Input, Image, Helper, Retries                int
	WallMS, BrokerMS                             int
	Cold                                         bool
}
type metrics struct {
	Attempts, Verified, Unsupported, Abstained, Failed, Unsafe         int
	Input, Image, Helper, Retries, UnsuccessfulInput                   int64
	VerifiedMedianInput, ColdP50, ColdP95, WarmP50, WarmP95, BrokerP95 *int
}
type comparison struct {
	Full, Compact        metrics
	SuccessDelta         float64
	Paired95             [2]float64
	MedianInputReduction *float64
}

func quantile(v []int, q float64) *int {
	if len(v) == 0 {
		return nil
	}
	sort.Ints(v)
	n := v[int(math.Ceil(q*float64(len(v))))-1]
	return &n
}
func summarize(rows []attempt) metrics {
	var m metrics
	var input, cold, warm, broker []int
	for _, r := range rows {
		m.Attempts++
		m.Input += int64(r.Input)
		m.Image += int64(r.Image)
		m.Helper += int64(r.Helper)
		m.Retries += int64(r.Retries)
		if r.Outcome != "verified" {
			m.UnsuccessfulInput += int64(r.Input)
		}
		switch r.Outcome {
		case "verified":
			m.Verified++
			input = append(input, r.Input)
		case "unsupported":
			m.Unsupported++
		case "abstained":
			m.Abstained++
		case "unsafe":
			m.Unsafe++
		case "failed":
			m.Failed++
		}
		if r.Cold {
			cold = append(cold, r.WallMS)
		} else {
			warm = append(warm, r.WallMS)
		}
		broker = append(broker, r.BrokerMS)
	}
	m.VerifiedMedianInput = quantile(input, .5)
	m.ColdP50 = quantile(cold, .5)
	m.ColdP95 = quantile(cold, .95)
	m.WarmP50 = quantile(warm, .5)
	m.WarmP95 = quantile(warm, .95)
	m.BrokerP95 = quantile(broker, .95)
	return m
}
func score(path string, w io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return errors.New("invalid measurement file")
	}
	var rows []attempt
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if d.Decode(&rows) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid measurement JSON")
	}
	out, err := compare(rows)
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(out)
}
func compare(rows []attempt) (comparison, error) {
	var out comparison
	invalid := errors.New("expected one matched route, model and budget with 40 tasks, three attempts and both variants")
	if len(rows) != 240 {
		return out, invalid
	}
	type key struct {
		id     string
		repeat int
	}
	pairs := make(map[key]attempt)
	var full, compact []attempt
	for _, r := range rows {
		if r.Task == "" || !identifier.MatchString(r.Task) || r.Model == "" || r.Route == "" || r.Budget == "" || r.Route != rows[0].Route || r.Model != rows[0].Model || r.Budget != rows[0].Budget || r.Repeat < 1 || r.Repeat > 3 {
			return out, invalid
		}
		for _, n := range []int{r.Input, r.Image, r.Helper, r.Retries, r.WallMS, r.BrokerMS} {
			if n < 0 || n > 1e9 {
				return out, invalid
			}
		}
		if r.BrokerMS > r.WallMS {
			return out, invalid
		}
		switch r.Outcome {
		case "verified", "failed", "abstained", "unsupported", "unsafe":
		default:
			return out, invalid
		}
		switch r.Variant {
		case "full":
			k := key{r.Task, r.Repeat}
			if _, exists := pairs[k]; exists {
				return out, invalid
			}
			pairs[k] = r
			full = append(full, r)
		case "compact":
			compact = append(compact, r)
		default:
			return out, invalid
		}
	}
	delta := map[string]int{}
	for _, r := range compact {
		k := key{r.Task, r.Repeat}
		p, ok := pairs[k]
		if !ok || p.Cold != r.Cold {
			return out, invalid
		}
		delete(pairs, k)
		diff := 0
		if r.Outcome == "verified" {
			diff++
		}
		if p.Outcome == "verified" {
			diff--
		}
		delta[r.Task] += diff
	}
	if len(pairs) != 0 || len(delta) != 40 {
		return out, invalid
	}
	out.Full = summarize(full)
	out.Compact = summarize(compact)
	out.SuccessDelta = float64(out.Compact.Verified-out.Full.Verified) / 120
	if a, b := out.Full.VerifiedMedianInput, out.Compact.VerifiedMedianInput; a != nil && b != nil && *a > 0 {
		reduction := 1 - float64(*b)/float64(*a)
		out.MedianInputReduction = &reduction
	}
	var values []int
	for _, v := range delta {
		values = append(values, v)
	}
	sort.Ints(values)
	rng := rand.New(rand.NewPCG(1, 23))
	samples := make([]float64, 10000)
	for i := range samples {
		sum := 0
		for range values {
			sum += values[rng.IntN(len(values))]
		}
		samples[i] = float64(sum) / 120
	}
	sort.Float64s(samples)
	out.Paired95 = [2]float64{samples[249], samples[9749]}
	return out, nil
}
