package policy

const defaultScoreVersion = "release0-default-v1"

type DefaultScorer struct{}

func (DefaultScorer) Score(in ScoreInput) ScoreBreakdown {
	quality := weighted(clampPercent(in.Candidate.QualityPercent), 4000)
	capacity := weighted(clampPercent(in.CapacityPercent), 2000)
	health := weighted(clampPercent(in.Candidate.HealthPercent), 1500)
	latency := weighted(latencyPercent(in.Candidate.LatencyMS), 1000)
	context := weighted(contextPercent(in.Candidate.ContextWindow, in.RequiredContext), 1000)
	stability := weighted(clampPercent(in.Candidate.StabilityPercent), 500)

	return ScoreBreakdown{
		Version: defaultScoreVersion, Quality: quality, Capacity: capacity,
		Health: health, Latency: latency, Context: context, Stability: stability,
		Total:             quality + capacity + health + latency + context + stability,
		CapacityDimension: in.CapacityDimension,
	}
}

func weighted(percent int, maximum int64) int64 {
	return int64(percent) * maximum / 100
}

func clampPercent(value int) int {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func latencyPercent(latencyMS int64) int {
	if latencyMS <= 0 {
		return 100
	}
	if latencyMS >= 5000 {
		return 0
	}
	return int(100 - latencyMS*100/5000)
}

func contextPercent(window, required int64) int {
	if required <= 0 {
		return 100
	}
	if window <= 0 {
		return 0
	}
	if window >= required {
		return 100
	}
	return ratioPercent(window, required)
}

func ratioPercent(numerator, denominator int64) int {
	if numerator <= 0 || denominator <= 0 {
		return 0
	}
	if numerator >= denominator {
		return 100
	}
	return int(numerator * 100 / denominator)
}
