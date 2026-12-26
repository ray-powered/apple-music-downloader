package textmorph

func Smoothstep(a, b, x float32) float32 {
	if b <= a {
		if x >= b {
			return 1
		}
		return 0
	}
	t := Unit((x - a) / (b - a))
	return t * t * (3 - 2*t)
}
