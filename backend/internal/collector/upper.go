package collector

import "unicode"

// specialUpper holds the unconditional SpecialCasing.txt upper-case mappings that expand to several code points
// (String.prototype.toUpperCase applies them; unicode.ToUpper does not).
var specialUpper = map[rune]string{
	0x00DF: "SS", 0x0149: "ʼN", 0x01F0: "J̌", 0x0390: "Ϊ́", 0x03B0: "Ϋ́",
	0x0587: "ԵՒ", 0x1E96: "H̱", 0x1E97: "T̈", 0x1E98: "W̊", 0x1E99: "Y̊",
	0x1E9A: "Aʾ", 0x1F50: "Υ̓", 0x1F52: "Υ̓̀", 0x1F54: "Υ̓́",
	0x1F56: "Υ̓͂", 0x1FB6: "Α͂", 0x1FC6: "Η͂", 0x1FD2: "Ϊ̀",
	0x1FD3: "Ϊ́", 0x1FD6: "Ι͂", 0x1FD7: "Ϊ͂", 0x1FE2: "Ϋ̀",
	0x1FE3: "Ϋ́", 0x1FE4: "Ρ̓", 0x1FE6: "Υ͂", 0x1FE7: "Ϋ͂",
	0x1FF6: "Ω͂", 0x1FB3: "ΑΙ", 0x1FBC: "ΑΙ", 0x1FC3: "ΗΙ",
	0x1FCC: "ΗΙ", 0x1FF3: "ΩΙ", 0x1FFC: "ΩΙ",
	0xFB00: "FF", 0xFB01: "FI", 0xFB02: "FL", 0xFB03: "FFI", 0xFB04: "FFL", 0xFB05: "ST", 0xFB06: "ST",
	0xFB13: "ՄՆ", 0xFB14: "ՄԵ", 0xFB15: "ՄԻ", 0xFB16: "ՎՆ", 0xFB17: "ՄԽ",
}

func toUpperRune(c rune) rune { return unicode.ToUpper(c) }
