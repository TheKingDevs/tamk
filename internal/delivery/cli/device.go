package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/usecase"
)

// tamk device: connect the phone or emulator tamk installs to and
// logs from, by the method that fits this system.
//
// The literal flag forms are the primary surface:
//
//	tamk device --list                 known devices, ids, real states
//	tamk device --connect              guided Wi-Fi flow (two ports)
//	tamk device --connect 192.168.0.10:37123
//	tamk device --connect 1            reconnect a known device by id
//	tamk device --remove 1             forget a known device
//
// The subcommands say the same things and stay as aliases:
//
//	tamk device list|status|methods
//	tamk device connect [--method usb|emulator] [host:port|serial|id]
//	tamk device pair 192.168.0.10:40231   code at a masked prompt
//	tamk device pair --from-connected     ask a connected device to
//	                                      enable its pairing code
//	tamk device remove 1
//	tamk device disconnect 192.168.0.10:37123
//	tamk device use emulator-5554   remember the default device
//
// Every connected device becomes known with a short stable id, so
// `tamk install --device <id>` and `tamk logs --device <id>` never
// need the address retyped. A successful connect is also the
// remembered default for plain `tamk logs` / `tamk install --adb`.
// The pairing code is only read at a masked prompt: there is
// deliberately no flag for it, so it cannot land in shell history,
// argv, logs or state files.

// guidedConnectValue marks `--connect` given without a value: the
// guided two-port Wi-Fi flow. It doubles as an explicit spelling,
// '--connect guided', and shows in help as the flag's no-value
// form. No real serial or address is the word "guided".
const guidedConnectValue = "guided"

func newDeviceCmd(cfg *config.Config) *cobra.Command {
	uc := usecase.NewDeviceUseCase(cfg)
	var listFlag bool
	var connectFlag, removeFlag, methodName, pairEndpoint string
	var attempts int
	var noSelect bool
	cmd := &cobra.Command{
		Use:   "device",
		Short: "Connect a phone or emulator (USB, Wi-Fi, emulator) for install and logs",
		Long: `Connect the device tamk installs to and shows logs from, by the
method that fits this system: USB or an emulator on a computer,
Wi-Fi (wireless debugging) anywhere including Termux on the same
phone. The local-network QR page ('tamk install') needs no
connection at all.

  tamk device --list             known devices with ids and real states
  tamk device --connect          guided Wi-Fi flow (pairing, then connect)
  tamk device --connect 192.168.0.10:37123
  tamk device --connect 1        reconnect known device 1
  tamk device --remove 1         forget known device 1
  tamk device                    status and the recommended method here

The same actions as subcommands (aliases, same behavior):

  tamk device list               same as --list
  tamk device connect --method usb
  tamk device connect --method emulator
  tamk device connect 192.168.0.10:37123 --pair 192.168.0.10:40231
  tamk device pair 192.168.0.10:40231
  tamk device pair --from-connected 1
  tamk device remove 1           same as --remove 1
  tamk device disconnect 192.168.0.10:37123
  tamk device use emulator-5554  remember the default device
  tamk device methods            which methods exist on which system

Every connected device becomes known with a short stable id (see
--list), so 'tamk install --device <id>' and 'tamk logs --device
<id>' reach it without retyping the address. --remove forgets a
known device and disconnects it when it is connected over Wi-Fi.

Wireless debugging (Android 11+) has TWO different addresses, and
mixing them is the classic failure: the pairing address and
6-digit code live under 'Pair device with pairing code', while the
connect address is on the main Wireless debugging screen, with a
different port. The pairing port only accepts the code and refuses
connections. 'tamk device --connect' with no address walks through
both steps in order and warns on the spot if the pairing address
is typed where the connect address belongs.

A successful connect is remembered as the default: plain 'tamk
logs' and 'tamk install --adb' then reach that device. 'tamk
device use --clear' forgets the default. A method that does not
exist on this system says so and names the one to use instead.

One optional shortcut: when a phone is already connected and
trusted (USB, or Wi-Fi it paired with before), newer adb
(platform-tools 37.0.4+) can ask it to enable its wireless
pairing code, so the pairing screen may not need opening by hand:
'tamk device pair --from-connected [id]', also offered inside the
guided flow. It cannot do a first pairing (an untrusted host has
no connection to ask through), the code still has to be read on
the phone, and an adb without the feature falls back to the
manual pairing screen with a clean message.`,
		// One positional argument is allowed because
		// '--connect <target>' (space form) leaves the target
		// positional: a flag with an optional value cannot also
		// consume the next word. '--connect=<target>' sets the
		// flag value directly. Both forms mean the same.
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				if connectFlag != guidedConnectValue {
					return fmt.Errorf("unexpected argument %q: use 'tamk device --connect %s' to connect it, 'tamk device --list' to list devices, or a subcommand ('tamk device --help')", args[0], args[0])
				}
				connectFlag = args[0]
			}
			actions := 0
			for _, set := range []bool{listFlag, connectFlag != "", removeFlag != ""} {
				if set {
					actions++
				}
			}
			if actions > 1 {
				return fmt.Errorf("pass one action at a time: --list, --connect or --remove")
			}
			switch {
			case listFlag:
				return runDeviceList(cmd, uc)
			case removeFlag != "":
				return runDeviceRemove(cmd, uc, removeFlag)
			case connectFlag == guidedConnectValue:
				method, err := usecase.ParseDeviceMethod(methodName)
				if err != nil {
					return err
				}
				if method != "" && method != usecase.MethodWiFi {
					// --connect with no address but a method is
					// the attached-device connect, not the guide.
					return runDeviceConnect(cmd, uc, connectRequest{
						method: method, attempts: attempts, noSelect: noSelect,
					})
				}
				if pairEndpoint != "" {
					return fmt.Errorf("--pair needs the connect address too: 'tamk device --connect <connect-host:port> --pair <pairing-host:port>', or plain 'tamk device --connect' for the guided flow")
				}
				return runGuidedWiFiConnect(cmd, uc, attempts, noSelect)
			case connectFlag != "":
				method, err := usecase.ParseDeviceMethod(methodName)
				if err != nil {
					return err
				}
				return runDeviceConnect(cmd, uc, connectRequest{
					method: method, target: connectFlag,
					pairEndpoint: pairEndpoint, attempts: attempts, noSelect: noSelect,
				})
			default:
				if methodName != "" || pairEndpoint != "" {
					return fmt.Errorf("--method and --pair belong to --connect: 'tamk device --connect --method usb' or 'tamk device --connect <host:port> --pair <pairing-host:port>'")
				}
				return runDeviceStatus(cmd, uc)
			}
		},
	}
	cmd.Flags().BoolVar(&listFlag, "list", false, "List known devices with ids and real states (same as 'tamk device list')")
	cmd.Flags().StringVar(&connectFlag, "connect", "", "Connect a device: a Wi-Fi host:port, a serial, or a known id; with no value, the guided Wi-Fi flow")
	cmd.Flags().Lookup("connect").NoOptDefVal = guidedConnectValue
	cmd.Flags().StringVar(&removeFlag, "remove", "", "Remove a known device by id (disconnects it first when connected over Wi-Fi)")
	cmd.Flags().StringVar(&methodName, "method", "", "Connection method for --connect: usb, wifi, emulator (see 'tamk device methods')")
	cmd.Flags().StringVar(&pairEndpoint, "pair", "", "With --connect <host:port>: pair first with this pairing host:port (code at a masked prompt)")
	cmd.Flags().IntVar(&attempts, "attempts", 3, "Wi-Fi connect attempts before giving up (1-5, with a wait between)")
	cmd.Flags().BoolVar(&noSelect, "no-remember", false, "Connect without remembering this as the default device")
	cmd.AddCommand(newDeviceListCmd(uc))
	cmd.AddCommand(newDeviceStatusCmd(uc))
	cmd.AddCommand(newDeviceMethodsCmd(uc))
	cmd.AddCommand(newDeviceConnectCmd(uc))
	cmd.AddCommand(newDevicePairCmd(uc))
	cmd.AddCommand(newDeviceRemoveCmd(uc))
	cmd.AddCommand(newDeviceDisconnectCmd(uc))
	cmd.AddCommand(newDeviceUseCmd(uc))
	return cmd
}

func runDeviceStatus(cmd *cobra.Command, uc *usecase.DeviceUseCase) error {
	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	renderDeviceOverview(cmd.OutOrStdout(), uc.Status(ctx), uc.ADBInstallGuidance(), termWidth())
	return nil
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func newDeviceStatusCmd(uc *usecase.DeviceUseCase) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show this system, adb, connected devices and the recommended method",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeviceStatus(cmd, uc)
		},
	}
}

func newDeviceListCmd(uc *usecase.DeviceUseCase) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List known devices with ids and real states (same as --list)",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeviceList(cmd, uc)
		},
	}
}

func runDeviceList(cmd *cobra.Command, uc *usecase.DeviceUseCase) error {
	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	devices, err := uc.List(ctx)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if uc.ADBPath() == "" && len(devices) > 0 {
		fmt.Fprintln(out, "adb was not found, so states below are unverified (shown as disconnected).")
		fmt.Fprintf(out, "  %s.\n", capitalize(uc.ADBInstallGuidance()))
	}
	renderDeviceList(out, devices, uc.Platform(), termWidth(), true)
	return nil
}

func newDeviceMethodsCmd(uc *usecase.DeviceUseCase) *cobra.Command {
	return &cobra.Command{
		Use:   "methods",
		Short: "Show which connection methods exist on which system",
		Long: `The method x system matrix for connecting a device. The
recommended method per system is marked; a method marked "no" on
your system is refused with the alternative named, never faked.
Installing has one extra path everywhere: the local-network QR
page ('tamk install'), which needs no connection.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			renderDeviceMethods(cmd.OutOrStdout(), uc.Platform(), termWidth())
			return nil
		},
	}
}

// connectRequest is one connect invocation, shared by the
// --connect flag form and the connect subcommand so the two can
// never drift apart.
type connectRequest struct {
	method       usecase.DeviceMethod
	target       string
	pairEndpoint string
	attempts     int
	noSelect     bool
}

func runDeviceConnect(cmd *cobra.Command, uc *usecase.DeviceUseCase, req connectRequest) error {
	if req.attempts < 1 || req.attempts > 5 {
		return fmt.Errorf("--attempts must be between 1 and 5 (retries are bounded on purpose)")
	}
	// Validate both addresses, and that they are not the same
	// address, before asking for the pairing code: a mistyped
	// address must never cost a code entry, because the code
	// changes when the pairing screen closes.
	if req.pairEndpoint != "" {
		pairEndpoint, err := usecase.ParseDeviceEndpoint(req.pairEndpoint)
		if err != nil {
			return err
		}
		connectEndpoint, err := usecase.ParseDeviceEndpoint(req.target)
		if err != nil {
			return err
		}
		if connectEndpoint == pairEndpoint {
			return fmt.Errorf("%s is the pairing address, not the connect address: the pairing port only accepts the pairing code and refuses connections. The connect address is on the phone's main Wireless debugging screen, with a different port; pass it as the --connect value and keep the pairing address in --pair", pairEndpoint)
		}
	}
	pairCode := ""
	if req.pairEndpoint != "" {
		code, err := askPairingCode()
		if err != nil {
			return err
		}
		pairCode = code
	}
	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	dev, err := uc.Connect(ctx, usecase.ConnectOptions{
		Method:       req.method,
		Target:       req.target,
		PairEndpoint: req.pairEndpoint,
		PairCode:     pairCode,
		Attempts:     req.attempts,
		NoSelect:     req.noSelect,
		Out:          cmd.OutOrStdout(),
	})
	if err != nil {
		return err
	}
	renderConnected(cmd.OutOrStdout(), dev, req.noSelect)
	return nil
}

func newDeviceConnectCmd(uc *usecase.DeviceUseCase) *cobra.Command {
	var methodName, pairEndpoint string
	var attempts int
	var noSelect bool
	cmd := &cobra.Command{
		Use:   "connect [host:port | serial | id]",
		Short: "Connect a device by USB, emulator or Wi-Fi and remember it",
		Long: `Connect a device and remember it as the default for 'tamk logs'
and 'tamk install --adb'. Same as the --connect flag form:
'tamk device --connect <host:port|serial|id>'.

  tamk device connect --method usb
  tamk device connect --method emulator
  tamk device connect emulator-5554
  tamk device connect 192.168.0.10:37123
  tamk device connect 1
  tamk device connect 192.168.0.10:37123 --pair 192.168.0.10:40231

The Wi-Fi address is the connect address on the phone's main
Wireless debugging screen, not the pairing address (the ports
differ; the pairing port refuses connections). With --pair, tamk
pairs first using the pairing address and the 6-digit code it asks
at a masked prompt (never a flag, never logged, never stored).
Connect retries a few times with a wait between attempts, then
reports the reason and what to check. Run without arguments on a
terminal for the guided two-step Wi-Fi flow, the same as plain
'tamk device --connect'.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			method, err := usecase.ParseDeviceMethod(methodName)
			if err != nil {
				return err
			}
			target := ""
			if len(args) > 0 {
				target = args[0]
			}
			if target == "" && method == "" && pairEndpoint == "" {
				if stdinIsTerminal() {
					return runGuidedWiFiConnect(cmd, uc, attempts, noSelect)
				}
				return fmt.Errorf("which device? Run 'tamk device --connect' for the guided Wi-Fi flow, or pass an address or id: 'tamk device --connect 192.168.0.10:37123', 'tamk device --connect 1' (ids from 'tamk device --list'), or a method: 'tamk device connect --method usb'")
			}
			if target == "" && pairEndpoint != "" {
				return fmt.Errorf("--pair needs the connect address too: 'tamk device connect <connect-host:port> --pair <pairing-host:port>', or plain 'tamk device --connect' for the guided flow")
			}
			return runDeviceConnect(cmd, uc, connectRequest{
				method: method, target: target,
				pairEndpoint: pairEndpoint, attempts: attempts, noSelect: noSelect,
			})
		},
	}
	cmd.Flags().StringVar(&methodName, "method", "", "Connection method: usb, wifi, emulator (lan/local install without connecting; see 'tamk device methods')")
	cmd.Flags().StringVar(&pairEndpoint, "pair", "", "Pair first with this pairing host:port (the code is asked at a masked prompt)")
	cmd.Flags().IntVar(&attempts, "attempts", 3, "Wi-Fi connect attempts before giving up (1-5, with a wait between)")
	cmd.Flags().BoolVar(&noSelect, "no-remember", false, "Connect without remembering this as the default device")
	return cmd
}

// runGuidedWiFiConnect is the two-port wireless-debugging flow,
// step by step as the phone shows it: pairing first (address and
// code from the 'Pair device with pairing code' screen), then the
// connect address from the main Wireless debugging screen, with
// the difference stated at each step. Typing the pairing address
// where the connect address belongs is warned about on the spot
// and asked again, and a mistyped address is explained and asked
// again, so neither mistake reaches adb.
func runGuidedWiFiConnect(cmd *cobra.Command, uc *usecase.DeviceUseCase, attempts int, noSelect bool) error {
	if attempts < 1 || attempts > 5 {
		return fmt.Errorf("--attempts must be between 1 and 5 (retries are bounded on purpose)")
	}
	if err := uc.CheckMethod(usecase.MethodWiFi, usecase.PurposeConnect); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	fmt.Fprintln(out, "Wi-Fi connection (wireless debugging) uses two different addresses:")
	fmt.Fprintln(out, "  1. the pairing address and code, only the first time, and")
	fmt.Fprintln(out, "  2. the connect address, with a different port.")
	fmt.Fprintln(out, "The pairing port only accepts the code and refuses connections, so the")
	fmt.Fprintln(out, "two must not be mixed. On the phone, open Settings > Developer options >")
	fmt.Fprintln(out, "Wireless debugging and turn it on.")
	fmt.Fprintln(out)

	pairingEndpoint := ""
	answer, err := ask("Have you already paired this device before? [y/N]", "")
	if err != nil {
		return guidedCanceled(err)
	}
	alreadyPaired := isYes(answer)
	if !alreadyPaired {
		offerEnablePairingCode(cmd, uc, out)
		fmt.Fprintln(out)
		fmt.Fprintln(out, "Step 1 of 2 — Pairing (first time only)")
		fmt.Fprintln(out, "  On the phone, tap 'Pair device with pairing code'. That screen shows")
		fmt.Fprintln(out, "  an address (IP:port) and a 6-digit code. Keep it open.")
		endpoint, err := askEndpoint(out, "Pairing address (host:port from the pairing screen)")
		if err != nil {
			return err
		}
		pairingEndpoint = endpoint
		if err := uc.CheckMethod(usecase.MethodWiFi, usecase.PurposeConnect); err != nil {
			return err
		}
		code, err := askPairingCode()
		if err != nil {
			return err
		}
		ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		err = uc.Pair(ctx, pairingEndpoint, code)
		cancel()
		if err != nil {
			return err
		}
		fmt.Fprintln(out, "Paired. Pairing alone does not connect the device; that is step 2.")
	} else if last, ok := uc.LastPairingEndpoint(); ok {
		pairingEndpoint = last
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, "Step 2 of 2 — Connect")
	fmt.Fprintln(out, "  Go back to the main Wireless debugging screen on the phone. It shows")
	fmt.Fprintln(out, "  its own address (IP:port) — the connect address. Its port is different")
	fmt.Fprintln(out, "  from the pairing port; the pairing address will not connect.")
	for {
		endpoint, err := askEndpoint(out, "Connect address (host:port from the main Wireless debugging screen)")
		if err != nil {
			return err
		}
		if pairingEndpoint != "" && endpoint == pairingEndpoint {
			fmt.Fprintf(out, "  That is the pairing address (%s), not the connect address: the pairing\n", endpoint)
			fmt.Fprintln(out, "  port only accepts the pairing code and refuses connections. Look at the")
			fmt.Fprintln(out, "  main Wireless debugging screen and type the address shown there instead.")
			continue
		}
		return runDeviceConnect(cmd, uc, connectRequest{
			method: usecase.MethodWiFi, target: endpoint,
			attempts: attempts, noSelect: noSelect,
		})
	}
}

// offerEnablePairingCode is the optional shortcut inside the
// guided flow: when exactly one phone is already connected and
// ready, ask whether to have it enable its wireless pairing code
// (newer adb only) before opening the pairing screen by hand.
// Declining, an adb without the feature, a timeout, or any other
// failure all land in the same place: a clean line and the manual
// step 1 below. Success only asks the phone to show a code; the
// pairing address and code are still read on the phone in step 1,
// and the text says so instead of promising automatic pairing.
func offerEnablePairingCode(cmd *cobra.Command, uc *usecase.DeviceUseCase, out io.Writer) {
	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	dev, ok := uc.ReadyTrustedDevice(ctx)
	cancel()
	if !ok {
		return
	}
	name := dev.Serial
	if dev.Model != "" {
		name += " (" + dev.Model + ")"
	}
	fmt.Fprintln(out)
	fmt.Fprintf(out, "%s is already connected and ready. With a newer adb, tamk can ask\n", name)
	fmt.Fprintln(out, "it to enable its wireless pairing code, so you may not need to open")
	fmt.Fprintln(out, "the pairing screen by hand. The code still has to be read on the")
	fmt.Fprintln(out, "phone either way.")
	answer, err := ask("Try asking the connected device to show a pairing code first? [y/N]", "")
	if err != nil || !isYes(answer) {
		return
	}
	ctx, cancel = signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	asked, err := uc.EnablePairingCode(ctx, dev.Serial)
	cancel()
	if err != nil {
		printWrapped(out, "That shortcut did not work: "+err.Error(), termWidth(), "  ")
		fmt.Fprintln(out, "Continuing with pairing by hand below.")
		return
	}
	renderPairingCodeEnabled(out, asked)
}

// renderPairingCodeEnabled states exactly what the shortcut did
// and did not do: the phone was asked to show a code, nothing is
// paired yet, and the code is read on the phone, never by tamk.
func renderPairingCodeEnabled(out io.Writer, dev usecase.DeviceInfo) {
	name := dev.Serial
	if dev.Model != "" {
		name += " (" + dev.Model + ")"
	}
	fmt.Fprintf(out, "Asked %s to enable its wireless pairing code.\n", name)
	fmt.Fprintln(out, "Look at the phone: the pairing code screen (or a notification for")
	fmt.Fprintln(out, "it) should appear there. tamk cannot read the code for you and")
	fmt.Fprintln(out, "nothing is paired yet: pairing still needs the pairing address")
	fmt.Fprintln(out, "and the 6-digit code from that screen. If nothing appears on the")
	fmt.Fprintln(out, "phone, open 'Pair device with pairing code' by hand instead")
	fmt.Fprintln(out, "(Settings > Developer options > Wireless debugging).")
}

// askEndpoint prompts until a valid host:port is typed, explaining
// each mistyped address instead of failing the whole flow. An
// empty answer cancels.
func askEndpoint(out io.Writer, question string) (string, error) {
	for {
		answer, err := ask(question, "")
		if err != nil {
			return "", guidedCanceled(err)
		}
		answer = strings.TrimSpace(answer)
		if answer == "" {
			return "", fmt.Errorf("canceled: no address given. Run 'tamk device --connect' again when the phone's wireless debugging screen is open")
		}
		endpoint, err := usecase.ParseDeviceEndpoint(answer)
		if err != nil {
			printWrapped(out, capitalize(err.Error()), termWidth(), "  ")
			printWrapped(out, "Try again, copying the address exactly as the phone shows it.", termWidth(), "  ")
			continue
		}
		return endpoint, nil
	}
}

func guidedCanceled(err error) error {
	return fmt.Errorf("canceled: run 'tamk device --connect' again when the phone's wireless debugging screen is open")
}

func isYes(answer string) bool {
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes", "s", "sim":
		return true
	}
	return false
}

func renderConnected(out io.Writer, dev usecase.DeviceInfo, noSelect bool) {
	name := dev.Serial
	if dev.Model != "" {
		name += " (" + dev.Model + ")"
	}
	if dev.ID != "" {
		name += fmt.Sprintf(" [id %s]", dev.ID)
	}
	fmt.Fprintf(out, "Connected to %s by %s: %s.\n", name, dev.Kind, dev.StateHint())
	if !noSelect {
		fmt.Fprintln(out, "Remembered as the default device: 'tamk logs' and 'tamk install --adb' use it now.")
	}
	if dev.ID != "" {
		fmt.Fprintf(out, "Install to it with 'tamk install --device %s'; see its logs with 'tamk logs --device %s'.\n", dev.ID, dev.ID)
	}
}

func newDevicePairCmd(uc *usecase.DeviceUseCase) *cobra.Command {
	var noConnect, fromConnected bool
	cmd := &cobra.Command{
		Use:   "pair [host:port]",
		Short: "Pair with wireless debugging (code asked at a masked prompt)",
		Long: `Pair this device with the phone's wireless debugging, once.
On the phone: Settings > Developer options > Wireless debugging >
Pair device with pairing code. Pass that screen's address; tamk
asks the 6-digit code at a masked prompt. There is no flag for the
code on purpose: it must not land in shell history, the process
list, logs or state files.

Pairing alone does not connect the device. On a terminal tamk then
asks for the connect address from the main Wireless debugging
screen (a different port) and connects right away; --no-connect
skips that. The guided 'tamk device --connect' does both steps
with the screens explained in order.

With --from-connected, tamk instead asks a phone that is already
connected and trusted (USB, or Wi-Fi it paired with before; pass
its id or serial when several are ready) to enable its wireless
pairing code, so the pairing screen may not need opening by hand.
That needs a newer adb (platform-tools 37.0.4+); an older adb, no
ready device, or a device that does not answer falls back to
pairing by hand on a terminal, with a clean message either way.
It cannot do a first pairing — an untrusted host has no
connection to ask through — and it does not pair by itself: the
pairing address and code still have to be read on the phone and
given to 'tamk device pair <host:port>' or the guided flow.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			arg := ""
			if len(args) > 0 {
				arg = args[0]
			}
			if fromConnected {
				return runEnablePairingCode(cmd, uc, arg, noConnect)
			}
			return runManualPair(cmd, uc, arg, noConnect)
		},
	}
	cmd.Flags().BoolVar(&noConnect, "no-connect", false, "Only pair; do not ask for the connect address afterwards")
	cmd.Flags().BoolVar(&fromConnected, "from-connected", false, "Ask an already connected, trusted device to enable its wireless pairing code (newer adb; optional id/serial argument); falls back to pairing by hand")
	return cmd
}

// runEnablePairingCode is `pair --from-connected [id|serial]`:
// ask the trusted device to show a pairing code, then say exactly
// what remains to be done by hand. An adb without the feature, no
// ready device, or a timeout falls back to the manual pairing
// flow on a terminal instead of failing; off a terminal it is a
// clean error naming the manual path, never a fake success.
func runEnablePairingCode(cmd *cobra.Command, uc *usecase.DeviceUseCase, target string, noConnect bool) error {
	out := cmd.OutOrStdout()
	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	dev, err := uc.EnablePairingCode(ctx, target)
	cancel()
	if err == nil {
		renderPairingCodeEnabled(out, dev)
		fmt.Fprintln(out, "Then pair with the address and code on that screen:")
		fmt.Fprintln(out, "  tamk device pair <pairing-host:port>")
		fmt.Fprintln(out, "or run 'tamk device --connect' and answer that you have not paired yet.")
		return nil
	}
	fallback := errors.Is(err, usecase.ErrEnablePairingCodeUnsupported) ||
		errors.Is(err, usecase.ErrEnablePairingCodeTimeout) ||
		errors.Is(err, usecase.ErrNoReadyDeviceForPairingCode)
	if fallback && stdinIsTerminal() {
		printWrapped(out, "That shortcut did not work: "+err.Error(), termWidth(), "")
		fmt.Fprintln(out, "Falling back to pairing by hand.")
		return runManualPair(cmd, uc, "", noConnect)
	}
	return err
}

// runManualPair is the pairing flow by hand: pairing address and
// code from the phone's pairing screen, then the connect address.
func runManualPair(cmd *cobra.Command, uc *usecase.DeviceUseCase, endpoint string, noConnect bool) error {
	out := cmd.OutOrStdout()
	if endpoint == "" {
		if !stdinIsTerminal() {
			return fmt.Errorf("which pairing address? Use 'tamk device pair <host:port>' with the address from the phone's 'Pair device with pairing code' screen, or 'tamk device --connect' for the guided flow")
		}
		fmt.Fprintln(out, "On the phone: Settings > Developer options > Wireless debugging >")
		fmt.Fprintln(out, "'Pair device with pairing code'. That screen shows the pairing")
		fmt.Fprintln(out, "address and the 6-digit code; keep it open.")
		asked, err := askEndpoint(out, "Pairing address (host:port from the pairing screen)")
		if err != nil {
			return err
		}
		endpoint = asked
	}
	// Validate the address before asking the code, so a
	// mistyped address never costs a code entry (the code
	// changes when the pairing screen closes).
	normalized, err := usecase.ParseDeviceEndpoint(endpoint)
	if err != nil {
		return err
	}
	if err := uc.CheckMethod(usecase.MethodWiFi, usecase.PurposeConnect); err != nil {
		return err
	}
	code, err := askPairingCode()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	err = uc.Pair(ctx, normalized, code)
	cancel()
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Paired. Pairing alone does not connect the device.")
	if noConnect || !stdinIsTerminal() {
		fmt.Fprintln(out, "Now connect to the address on the phone's main Wireless debugging screen (a different port):")
		fmt.Fprintln(out, "  tamk device --connect <host:port>")
		return nil
	}
	fmt.Fprintln(out, "Go back to the main Wireless debugging screen: it shows the connect")
	fmt.Fprintln(out, "address, with a different port from the pairing address.")
	for {
		connectEndpoint, err := askEndpoint(out, "Connect address (host:port from the main Wireless debugging screen)")
		if err != nil {
			return err
		}
		if connectEndpoint == normalized {
			fmt.Fprintf(out, "  That is the pairing address (%s), not the connect address: the pairing\n", connectEndpoint)
			fmt.Fprintln(out, "  port only accepts the pairing code and refuses connections. Type the")
			fmt.Fprintln(out, "  address from the main Wireless debugging screen instead.")
			continue
		}
		return runDeviceConnect(cmd, uc, connectRequest{
			method: usecase.MethodWiFi, target: connectEndpoint, attempts: 3,
		})
	}
}

func newDeviceRemoveCmd(uc *usecase.DeviceUseCase) *cobra.Command {
	return &cobra.Command{
		Use:     "remove <id>",
		Aliases: []string{"rm"},
		Short:   "Remove a known device by id (same as --remove <id>)",
		Long: `Remove a known device from the registry by its id (from
'tamk device --list'; a serial or host:port also works). When the
device is connected over Wi-Fi it is disconnected first. Removing
the remembered default also clears the default. Pairing is not
undone on the phone: reconnecting later needs only the connect
address, not a new pairing code.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeviceRemove(cmd, uc, args[0])
		},
	}
}

func runDeviceRemove(cmd *cobra.Command, uc *usecase.DeviceUseCase, target string) error {
	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	result, err := uc.Remove(ctx, target)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	name := result.Device.Serial
	if result.Device.Model != "" {
		name += " (" + result.Device.Model + ")"
	}
	fmt.Fprintf(out, "Removed device %s: %s (%s).\n", result.Device.ID, name, result.Device.Kind)
	if result.Disconnected {
		fmt.Fprintln(out, "It was connected over Wi-Fi and has been disconnected.")
	}
	if result.Device.Selected {
		fmt.Fprintln(out, "It was the remembered default; no default is set now.")
	}
	return nil
}

// askPairingCode reads the code masked, like a password, and
// validates its shape without ever echoing it. A mistyped code
// (letter, space, wrong length) is explained and asked again on
// the spot: it never reaches adb, so no pairing attempt is spent
// on it. An empty answer cancels.
func askPairingCode() (string, error) {
	for {
		code, err := askSecret("Pairing code (6 digits from the phone):")
		if err != nil {
			if err == errPromptCanceled {
				return "", fmt.Errorf("pairing canceled")
			}
			return "", fmt.Errorf("pairing code required: enter the 6-digit code from the phone at the prompt")
		}
		if code == "" {
			return "", fmt.Errorf("pairing canceled: no code given")
		}
		valid, err := usecase.ValidatePairingCode(code)
		if err != nil {
			printWrapped(os.Stdout, capitalize(err.Error()), termWidth(), "  ")
			continue
		}
		return valid, nil
	}
}

func newDeviceDisconnectCmd(uc *usecase.DeviceUseCase) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "disconnect [id | host:port]",
		Short: "Disconnect a Wi-Fi device (USB/emulator: unplug or stop it)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := ""
			if len(args) > 0 {
				target = args[0]
			}
			if all && target != "" {
				return fmt.Errorf("pass either one address or --all, not both")
			}
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			if err := uc.Disconnect(ctx, target, all); err != nil {
				return err
			}
			if all {
				fmt.Fprintln(cmd.OutOrStdout(), "Disconnected every Wi-Fi device.")
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Disconnected %s.\n", target)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Disconnect every Wi-Fi device")
	return cmd
}

func newDeviceUseCmd(uc *usecase.DeviceUseCase) *cobra.Command {
	var clear bool
	cmd := &cobra.Command{
		Use:   "use [id | host:port | serial]",
		Short: "Remember a device as the default for logs and installs",
		Long: `Remember a device as the default 'tamk logs' and
'tamk install --adb' reach. A Wi-Fi address is connected first.
'tamk device use --clear' forgets the remembered device.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clear {
				if len(args) > 0 {
					return fmt.Errorf("pass either a device or --clear, not both")
				}
				if err := uc.ClearSelection(); err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), "Forgot the remembered device. 'tamk logs' will use the only ready device, or ask you to pick.")
				return nil
			}
			if len(args) == 0 {
				if selected, ok := uc.Selected(); ok {
					fmt.Fprintf(cmd.OutOrStdout(), "Remembered device: %s\n", selected)
					return nil
				}
				return fmt.Errorf("no device remembered yet: connect one ('tamk device connect ...') or pass one here ('tamk device use <serial or host:port>')")
			}
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			dev, err := uc.Use(ctx, args[0], cmd.OutOrStdout())
			if err != nil {
				return err
			}
			renderConnected(cmd.OutOrStdout(), dev, false)
			return nil
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "Forget the remembered device")
	return cmd
}
