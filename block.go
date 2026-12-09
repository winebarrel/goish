package goish

// A block consists of up to L-1 data lines (rows 1..L-1), one vertical
// checksum line (row L) and one diagonal checksum line (row L+2), where
// L = (bytes per line) - 2. Each row holds L bytes before its CRC: the
// row number followed by the data. Missing data rows at the end of the
// last block are treated as rows containing only their row number.
//
// The checksum lines satisfy, modulo 256:
//
//	column c (1 <= c < L):  sum_{r=1..L} M[r][c] = 0
//	diagonal d (0 <= d < L): sum_{r=1..L} M[r][(d+r) mod L] + H[(d+2) mod L] = 0
//
// H[0] is not transmitted (its place is taken by the row number of the
// diagonal checksum line); it is recovered from sum(H) = -L(L+1)/2.
// Together they allow recovery of any two lost rows.

// sumhMagic returns the sum of all diagonal checksums of a block.
func sumhMagic(l int) byte {
	return byte(-(l * (l + 1) / 2))
}

// newBlock returns rows 0..L (row 0 unused) initialized as empty rows.
func newBlock(l int) [][]byte {
	rows := make([][]byte, l+1)
	for r := 1; r <= l; r++ {
		rows[r] = make([]byte, l)
		rows[r][0] = byte(r)
	}
	return rows
}

// checksums computes the vertical (row L) and diagonal checksum rows.
// rows[1..L-1] must be filled; rows[L] is overwritten with the vertical sums.
func checksums(rows [][]byte, l int) (sumv, sumh []byte) {
	sumv = rows[l]
	clear(sumv)
	sumv[0] = byte(l)
	for r := 1; r < l; r++ {
		for c := 1; c < l; c++ {
			sumv[c] -= rows[r][c]
		}
	}

	h := make([]byte, l)
	for r := 1; r <= l; r++ {
		for i := range l {
			h[((i-r+2)%l+l)%l] -= rows[r][i]
		}
	}
	sumh = make([]byte, l)
	copy(sumh, h)
	sumh[0] = byte(l + 2)
	return sumv, sumh
}

// recoverRows reconstructs the rows listed in lost (row numbers in 1..L)
// using the checksums. rows[L] is the vertical checksum row and sumh is the
// diagonal checksum row (nil if missing). It returns false if the rows
// cannot be recovered.
func recoverRows(rows [][]byte, l int, lost []int, sumh []byte) bool {
	if len(lost) == 0 {
		return true
	}

	unknown := make([][]bool, l+1)
	for _, r := range lost {
		if r < 1 || r > l {
			return false
		}
		unknown[r] = make([]bool, l)
		clear(rows[r])
		rows[r][0] = byte(r)
		for c := 1; c < l; c++ {
			unknown[r][c] = true
		}
	}
	isUnknown := func(r, c int) bool {
		return unknown[r] != nil && unknown[r][c]
	}

	var h []byte
	if sumh != nil {
		h = make([]byte, l)
		copy(h, sumh)
		s := sumhMagic(l)
		for c := 1; c < l; c++ {
			s -= h[c]
		}
		h[0] = s
	}

	remaining := len(lost) * (l - 1)
	for remaining > 0 {
		progress := false

		// Vertical sums.
		for c := 1; c < l; c++ {
			ur, n := 0, 0
			var sum byte
			for r := 1; r <= l; r++ {
				if isUnknown(r, c) {
					ur = r
					n++
				} else {
					sum += rows[r][c]
				}
			}
			if n == 1 {
				rows[ur][c] = -sum
				unknown[ur][c] = false
				remaining--
				progress = true
			}
		}

		// Diagonal sums.
		if h != nil {
			for d := range l {
				ur, uc, n := 0, 0, 0
				sum := h[(d+2)%l]
				for r := 1; r <= l; r++ {
					c := (d + r) % l
					if isUnknown(r, c) {
						ur, uc = r, c
						n++
					} else {
						sum += rows[r][c]
					}
				}
				if n == 1 {
					rows[ur][uc] = -sum
					unknown[ur][uc] = false
					remaining--
					progress = true
				}
			}
		}

		if !progress {
			return false
		}
	}
	return true
}
