package peer

import (
	"strings"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode/decoder"
)

// ReadQr gives the text of a QR code drawn in lines, with # for a dark module.
func ReadQr(drawn string) (string, error) {
	matrix, err := gozxing.ParseStringToBitMatrix(drawn, "#", " ")
	if err != nil {
		return "", err
	}
	read, err := decoder.NewDecoder().DecodeWithoutHint(matrix)
	if err != nil {
		return "", err
	}
	return strings.ToValidUTF8(read.GetText(), "?"), nil
}
