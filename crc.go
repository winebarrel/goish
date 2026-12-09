package goish

// crcResidue is the CRC value obtained when the CRC is computed over
// data followed by its stored (complemented, big-endian) CRC.
const crcResidue = 0x1d0f

var crcTable = func() [256]uint16 {
	var t [256]uint16
	for i := range t {
		c := uint16(i) << 8
		for range 8 {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x1021
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

// crc16 updates a CRC-16/CCITT (MSB first, polynomial 0x1021) with p.
func crc16(crc uint16, p []byte) uint16 {
	for _, b := range p {
		crc = crc<<8 ^ crcTable[byte(crc>>8)^b]
	}
	return crc
}

// putCRC stores the complemented CRC of p[:n] in p[n] and p[n+1].
func putCRC(p []byte, n int) {
	crc := ^crc16(0xffff, p[:n])
	p[n] = byte(crc >> 8)
	p[n+1] = byte(crc)
}

// validCRC reports whether p ends with a valid CRC.
func validCRC(p []byte) bool {
	return crc16(0xffff, p) == crcResidue
}
