package otpimport

import (
	"bytes"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"net/url"
	"strings"
	"testing"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

const key = "JBSWY3DPEHPK3PXP" // made up, as every key here

func TestAcceptedForms(t *testing.T) {
	for in, want := range map[string]string{
		key:                              "otpauth://totp/account?secret=" + key,
		" jbsw y3dp ehpk 3pxp\n":         "otpauth://totp/account?secret=" + key,
		"JBSW-Y3DP-EHPK-3PXP":            "otpauth://totp/account?secret=" + key,
		"jbswy3dpehpk3pxpjbswy3dpee====": "otpauth://totp/account?secret=JBSWY3DPEHPK3PXPJBSWY3DPEE",
		"otpauth://totp/GitHub:mo?secret=" + key + "&issuer=GitHub":                      "otpauth://totp/GitHub:mo?secret=" + key + "&issuer=GitHub",
		"OTPAUTH://TOTP/GitHub%3Amo%40example.com?secret=" + strings.ToLower(key):        "otpauth://totp/GitHub:mo@example.com?secret=" + key + "&issuer=GitHub",
		"otpauth://totp/mo?secret=" + key + "&algorithm=SHA1&digits=6&period=30":         "otpauth://totp/mo?secret=" + key,
		"otpauth://totp/A%20B:mo?secret=" + key + "&algorithm=SHA256&digits=8&period=60": "otpauth://totp/A%20B:mo?secret=" + key + "&issuer=A%20B&algorithm=SHA256&digits=8&period=60",
		"otpauth://steam/mo?secret=" + key:                                               "steam://" + key,
		"otpauth://totp/Steam:mo?secret=" + key + "&digits=5":                            "steam://" + key,
		"steam://" + key: "steam://" + key,
		"otpauth://totp/Steam:mo?secret=" + key + "&issuer=Steam&digits=5&encoder=steam": "steam://" + key,
	} {
		codes, rest, err := Parse(in)
		if err != nil || len(codes) != 1 || rest != 0 {
			t.Errorf("%s: %v %v", in, codes, err)
			continue
		}
		if got := string(codes[0].Link().Reveal()); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", in, got, want)
		}
	}
}

func TestRefusedForms(t *testing.T) {
	if _, _, err := Parse("otpauth://hotp/x?secret=" + key + "&counter=1"); !errors.Is(err, ErrCounter) {
		t.Error(err)
	}
	for _, in := range []string{
		"", "https://github.com", "not a key", "123456", "JBSW", "otpauth://totp/x", "otpauth://totp/x?secret=0189",
		"otpauth://totp/x?secret=" + key + "&digits=4", "otpauth://totp/x?secret=" + key + "&digits=x",
		"otpauth://totp/x?secret=" + key + "&period=0", "otpauth://totp/x?secret=" + key + "&algorithm=MD5",
		"otpauth://totp/x?secret=" + key + "&secret=" + key, "otpauth://totp/x?secret=" + key + "&digits=6&digits=8",
		"otpauth://totp/x?secret=" + key + "&period=%GG", "otpauth://totp/x?secret=" + key + "&issuer=x#fragment",
		"otpauth-migration://offline", "otpauth-migration://offline?data=%%%", "otpauth-migration://offline?data=CgUKAw",
		"otpauth-migration://offline?data=" + url.QueryEscape(base64.StdEncoding.EncodeToString([]byte{0x0a, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01})),
	} {
		codes, _, err := Parse(in)
		if err == nil {
			t.Errorf("%q gave %v", in, codes)
		} else if strings.Contains(err.Error(), key) || len(in) > 0 && strings.Contains(err.Error(), in) {
			t.Errorf("the error repeats the input: %v", err)
		}
	}
}

func TestIssuerRoundTrip(t *testing.T) {
	issuer := "A+B&digits=8"
	code := Code{Issuer: issuer, Key: vault.NewSecret([]byte(key)), Algorithm: "SHA1", Digits: 6, Period: 30}
	defer code.Key.Wipe()
	link := code.Link()
	defer link.Wipe()
	got, _, err := Parse(string(link.Reveal()))
	if err != nil || len(got) != 1 || got[0].Issuer != issuer || got[0].Digits != 6 {
		t.Fatal("issuer changed the code settings", err)
	}
	got[0].Key.Wipe()
}

// field builds one length-delimited or number field of a protocol buffer.
func field(n int, v any) []byte {
	if i, ok := v.(int); ok {
		return []byte{byte(n << 3), byte(i)}
	}
	b := []byte(v.(string))
	return append([]byte{byte(n<<3 | 2), byte(len(b))}, b...)
}

func migration() string {
	raw, _ := base32.StdEncoding.DecodeString(key)
	account := func(fields ...[]byte) []byte { return field(1, string(bytes.Join(fields, nil))) }
	b := bytes.Join([][]byte{
		account(field(1, string(raw)), field(2, "mo@example.com"), field(3, "GitHub"), field(4, 1), field(5, 1), field(6, 2)),
		account(field(1, string(raw)+"abcde"), field(2, "Work:mo"), field(4, 2), field(5, 2), field(6, 2)),
		account(field(1, string(raw)), field(2, "counter"), field(6, 1), field(7, 3)),
		field(2, 1), field(3, 2), field(4, 0), field(5, 77),
	}, nil)
	return "otpauth-migration://offline?data=" + url.QueryEscape(base64.StdEncoding.EncodeToString(b))
}

func checkMigration(t *testing.T, text string) {
	t.Helper()
	codes, rest, err := Parse(text)
	if err != nil || len(codes) != 2 || rest != 1 {
		t.Fatalf("%v, %d more, %v", codes, rest, err)
	}
	if codes[0].Label() != "GitHub (mo@example.com)" || codes[1].Label() != "Work (mo)" {
		t.Error(codes[0].Label(), codes[1].Label())
	}
	if got := string(codes[0].Link().Reveal()); got != "otpauth://totp/GitHub:mo@example.com?secret="+key+"&issuer=GitHub" {
		t.Error(got)
	}
	if got := string(codes[1].Link().Reveal()); got != "otpauth://totp/Work:mo?secret=JBSWY3DPEHPK3PXPMFRGGZDF&issuer=Work&algorithm=SHA256&digits=8" {
		t.Error(got)
	}
}

func TestMigration(t *testing.T) {
	checkMigration(t, migration())
	checkMigration(t, strings.ReplaceAll(migration(), "%2B", "+"))
}

func qr(t *testing.T, text string, size int) *image.Gray {
	m, err := qrcode.NewQRCodeWriter().EncodeWithoutHint(text, gozxing.BarcodeFormat_QR_CODE, size, size)
	if err != nil {
		t.Fatal(err)
	}
	g := image.NewGray(image.Rect(0, 0, m.GetWidth(), m.GetHeight()))
	for y := range m.GetHeight() {
		for x := range m.GetWidth() {
			if !m.Get(x, y) {
				g.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	return g
}

func encode(t *testing.T, img image.Image, asJPEG bool) *bytes.Reader {
	var b bytes.Buffer
	err := png.Encode(&b, img)
	if asJPEG {
		b.Reset()
		err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 70})
	}
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b.Bytes())
}

func TestPictures(t *testing.T) {
	text := migration()
	plain := qr(t, text, 500)
	dark := image.NewGray(plain.Rect)
	for i, v := range plain.Pix {
		dark.Pix[i] = 255 - v
	}
	// A photo of a screen: the code lies in a larger grey picture, with noise.
	photo := image.NewGray(image.Rect(0, 0, 1600, 1200))
	r := rand.New(rand.NewPCG(1, 2))
	big := qr(t, text, 900)
	for y := range 1200 {
		for x := range 1600 {
			v := 120
			if image.Pt(x-300, y-120).In(big.Rect) {
				v = 40 + int(big.GrayAt(x-300, y-120).Y)*2/3
			}
			photo.SetGray(x, y, color.Gray{Y: uint8(max(0, min(255, v+r.IntN(60)-30)))})
		}
	}
	clear := image.NewNRGBA(plain.Rect) // black on nothing
	for i, v := range plain.Pix {
		if v == 0 {
			clear.Pix[i*4+3] = 255
		}
	}
	for name, f := range map[string]*bytes.Reader{
		"png": encode(t, plain, false), "jpeg": encode(t, plain, true), "dark": encode(t, dark, false),
		"photo": encode(t, photo, true), "transparent": encode(t, clear, false),
	} {
		got, err := ReadQR(f)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		checkMigration(t, got)
	}
}

func TestPicturesWithoutCode(t *testing.T) {
	if _, err := ReadQR(strings.NewReader("not a picture")); !errors.Is(err, ErrImage) {
		t.Error(err)
	}
	if _, err := ReadQR(encode(t, image.NewGray(image.Rect(0, 0, 300, 300)), false)); !errors.Is(err, ErrNoQR) {
		t.Error(err)
	}
	if _, err := ReadQR(encode(t, image.NewGray(image.Rect(0, 0, 1, 1)), false)); !errors.Is(err, ErrNoQR) {
		t.Error(err)
	}
}
