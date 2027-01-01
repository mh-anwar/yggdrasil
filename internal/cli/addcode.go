package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/client"
	"github.com/mh-anwar/yggdrasil/internal/otpimport"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/site"
)

const addCodeHelp = `
With --image it reads the QR code in a PNG or JPEG file: a screenshot, or a
photo of the phone's screen. Without it, it asks for the setup key or the
otpauth:// link; what you paste is not shown.

Where to find it:
- Google Authenticator: menu > Transfer accounts > Export. Photograph the QR
  code, or take the screenshot on another device.
- Aegis, Ente Auth, 2FAS and others: open the entry and show its QR code or key.
- Authy and Microsoft Authenticator give nothing out. Set up the authenticator
  again in the site's security settings and use the new QR code or key.

Bitwarden takes the code directly. For KeePassXC you get the key and the steps
to enter it by hand. 1Password scans the QR code from the screen itself.`

const twoFactorNote = `Before you go on: with the password and the code in the same password manager,
whoever opens it has both. That still protects you if the password leaks from
the site. For accounts where this matters, leave the code on your phone and
enter it yourself.
`

const checkCodeHelp = `
Run this yourself in a terminal. The password manager may ask you to unlock
or approve access. The check never displays the code or sends it to a site.
Only signing in can confirm the site accepts it.`

func checkCodeCmd(ctx context.Context, _ *command, args []string) error {
	var account string
	others, err := flags(args, func(f *flag.FlagSet) {
		f.StringVar(&account, "account", "", "")
	})
	if err != nil {
		return err
	}
	if len(others) != 1 {
		return usageError{"Say which site to check, such as example.com."}
	}
	page, err := site.Named(others[0])
	if err != nil || !page.Known() {
		return usageError{"Enter a site such as example.com. Never put a setup key in a command."}
	}
	if !atTerminal() {
		return errors.New("Check your authenticator in a terminal where you type yourself.")
	}
	c, err := dialUser(ctx, true)
	if err != nil {
		return err
	}
	defer c.Close()
	err = withCodeAccount(ctx, account, func(id string) error {
		return c.CheckCode(ctx, proto.CheckCode{URL: page.Origin(), Account: id})
	})
	switch {
	case errors.Is(err, proto.NewError(proto.NoField)):
		return errors.New("This entry has no authenticator code. Use ygg add-code SITE or enter the code from your phone when signing in.")
	case errors.Is(err, proto.NewError(proto.VaultError)):
		return errors.New("Your password manager could not supply a usable code. Check the authenticator settings in the selected entry.")
	case err != nil:
		return err
	}
	fmt.Println("Your password manager supplied a code. Nothing was sent to the site. Sign in to confirm it works.")
	return nil
}

func withCodeAccount(ctx context.Context, account string, run func(string) error) error {
	err := run(account)
	var e *proto.Error
	if !errors.As(err, &e) || e.Code != proto.AmbiguousAccount || len(e.Accounts) == 0 {
		return err
	}
	var lines []string
	for _, a := range e.Accounts {
		lines = append(lines, accountLine(a))
	}
	n, err := choose(ctx, "Several accounts fit this site:", lines)
	if err != nil {
		return err
	}
	return run(e.Accounts[n].ID)
}

func addCodeCmd(ctx context.Context, _ *command, args []string) error {
	var account, picture string
	others, err := flags(args, func(f *flag.FlagSet) {
		f.StringVar(&account, "account", "", "")
		f.StringVar(&picture, "image", "", "")
	})
	if err != nil {
		return err
	}
	if len(others) != 1 || others[0] == "" {
		return usageError{"Say which site the code is for, such as github.com."}
	}
	address := others[0]
	if page, err := site.Named(address); err != nil || !page.Known() {
		return usageError{"That is not a site, such as github.com. If it was the setup key: ygg asks for it later."}
	}
	if !atTerminal() {
		return errors.New("This shows or takes a secret, so it only works in a terminal where you type yourself, without redirecting input or output.")
	}
	fmt.Print(twoFactorNote, "\n")

	var text string
	if picture != "" {
		f, err := os.Open(picture)
		if err != nil {
			return fmt.Errorf("The picture could not be opened: %s", clean(picture))
		}
		text, err = readQR(ctx, f)
		f.Close()
		if err != nil {
			return err
		}
	} else {
		s, err := askHidden(ctx, "Paste the setup key or the otpauth:// link (not shown): ")
		if err != nil {
			return err
		}
		text = string(s.Reveal())
		s.Wipe()
	}
	codes, rest, err := otpimport.Parse(text)
	if err != nil {
		if picture != "" && errors.Is(err, otpimport.ErrFormat) {
			return errors.New("The QR code in this picture is not for an authenticator.")
		}
		return sentence(err)
	}
	defer func() {
		for _, c := range codes {
			c.Key.Wipe()
		}
	}()
	if rest > 0 {
		fmt.Printf("Your phone splits this export into %d QR codes. If the account is not listed here, use the picture of another one.\n", rest+1)
	}
	pick := 0
	if len(codes) > 1 {
		var lines []string
		for _, c := range codes {
			lines = append(lines, c.Label())
		}
		if pick, err = choose(ctx, "The picture holds several accounts:", lines); err != nil {
			return err
		}
	}
	code := codes[pick]

	c, err := dialUser(ctx, true)
	if err != nil {
		return err
	}
	defer c.Close()
	err = withCodeAccount(ctx, account, func(id string) error {
		return storeCode(ctx, c, address, id, code)
	})
	var e *proto.Error
	switch {
	case err == nil:
		fmt.Println("The code is stored in your password manager.")
	case errors.As(err, &e) && e.Code == proto.ManualStep && e.Vault == "keepassxc":
		if err := showOnce(ctx, func(w io.Writer) { keepassSteps(w, line(e.Name), code) }); err != nil {
			return err
		}
	case errors.As(err, &e) && e.Code == proto.ManualStep:
		fmt.Printf("Yggdrasil cannot store this for you. In 1Password, open the entry %q, choose\nEdit > add more > One-Time Password, and scan the QR code from the screen or\npaste the setup key.\n", line(e.Name))
	default:
		return err
	}
	fmt.Println("\nCheck the entry with ygg check-code SITE. Keep the code on your phone until a sign-in with the new one has worked.")
	if picture != "" {
		fmt.Printf("Then delete the picture, since anyone who has it can make your codes: %s\n", clean(picture))
	}
	return nil
}

var pictureTime = 10 * time.Second // a variable for the test

// readQR gives up after a while: a picture can be made so that looking for a
// code in it takes hours.
func readQR(ctx context.Context, f io.ReadSeeker) (string, error) {
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		text, err := otpimport.ReadQR(f)
		done <- result{text, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			return "", sentence(r.err)
		}
		return r.text, nil
	case <-time.After(pictureTime):
		return "", errors.New("Reading this picture takes too long. Cut it down to the QR code, or leave out --image and type the setup key instead.")
	case <-ctx.Done():
		return "", errStopped
	}
}

func storeCode(ctx context.Context, c *client.Client, site, account string, code otpimport.Code) error {
	link := code.Link()
	defer link.Wipe()
	return c.AddCode(ctx, proto.AddCode{URL: site, Account: account, OTPAuth: link})
}

func keepassSteps(w io.Writer, entry string, c otpimport.Code) {
	fmt.Fprintf(w, "KeePassXC takes codes only by hand. In KeePassXC:\n\n")
	fmt.Fprintf(w, "1. Right-click the entry %q > TOTP > Set up TOTP...\n", entry)
	fmt.Fprintf(w, "2. Secret key:\n\n   ")
	w.Write(c.Key.Reveal())
	fmt.Fprint(w, "\n\n")
	switch {
	case c.Steam:
		fmt.Fprintln(w, "3. Choose \"Steam token settings\".")
	case c.Digits != 6 || c.Period != 30 || c.Algorithm != "SHA1":
		fmt.Fprintf(w, "3. Choose \"Use custom settings\": algorithm %s, time step %s seconds, %s digits.\n",
			strings.Replace(c.Algorithm, "SHA", "SHA-", 1), strconv.Itoa(c.Period), strconv.Itoa(c.Digits))
	default:
		fmt.Fprintln(w, "3. Leave \"Default settings\" as it is.")
	}
	fmt.Fprintln(w, "4. Press OK, then save the database.")
}

// sentence makes the texts of other packages look like those here.
func sentence(err error) error {
	s := err.Error()
	return errors.New(strings.ToUpper(s[:1]) + s[1:] + ".")
}
