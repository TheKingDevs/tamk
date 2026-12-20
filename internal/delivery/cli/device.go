package cli

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/usecase"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// tamk device: connect the phone or emulator tamk installs to and
// logs from, by the method that fits this system.
//
//	tamk device                 status (platform, devices, recommended)
//	tamk device list            devices adb sees, with real states
//	tamk device methods         method x system matrix
//	tamk device connect --method usb
//	tamk device connect 192.168.0.10:37123            Wi-Fi
//	tamk device connect 192.168.0.10:37123 --pair 192.168.0.10:40231
//	tamk device pair 192.168.0.10:40231               code at a prompt
//	tamk device disconnect 192.168.0.10:37123
//	tamk device use emulator-5554   remember the default device
//
// A successful connect is remembered, so `tamk logs` and
// `tamk install --adb` reuse it. The pairing code is only read at
// a masked prompt: there is deliberately no flag for it, so it
// cannot land in shell history, argv, logs or state files.
func newDeviceCmd(cfg *config.Config) *cobra.Command {
	uc := usecase.NewDeviceUseCase(cfg)
	cmd := &cobra.Command{
		Use:   "device",
		Short: "Connect a phone or emulator (USB, Wi-Fi, emulator) for install and logs",
		Long: `Connect the device tamk installs to and shows logs from, by the
method that fits this system: USB or an emulator on a computer,
Wi-Fi (wireless debugging) anywhere including Termux on the same
phone. The local-network QR page ('tamk install') needs no
connection at all.

  tamk device                    status and the recommended method here
  tamk device list               devices and their real states
  tamk device methods            which methods exist on which system
  tamk device connect --method usb
  tamk device connect --method emulator
  tamk device connect 192.168.0.10:37123
  tamk device pair 192.168.0.10:40231
  tamk device disconnect 192.168.0.10:37123
  tamk device use emulator-5554

Wireless debugging (Android 11+): on the phone, Settings >
Developer options > Wireless debugging. Pair once with the address
and 6-digit code under 'Pair device with pairing code', then
connect to the address on the Wireless debugging screen itself;
the two ports differ. One command does both:
'tamk device connect <connect-host:port> --pair <pairing-host:port>'
and asks the code at a masked prompt.

A successful connect is remembered: plain 'tamk logs' and
'tamk install --adb' then reach that device. 'tamk device use
--clear' forgets it. A method that does not exist on this system
says so and names the one to use instead.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDeviceStatus(cmd, uc)
		},
	}
	cmd.AddCommand(newDeviceListCmd(uc))
	cmd.AddCommand(newDeviceStatusCmd(uc))
	cmd.AddCommand(newDeviceMethodsCmd(uc))
	cmd.AddCommand(newDeviceConnectCmd(uc))
	cmd.AddCommand(newDevicePairCmd(uc))
	cmd.AddCommand(newDeviceDisconnectCmd(uc))
	cmd.AddCommand(newDeviceUseCmd(uc))
	return cmd
}

func runDeviceStatus(cmd *cobra.Command, uc *usecase.DeviceUseCase) error {
	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	status := uc.Status(ctx)
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "System: %s\n", status.Platform.Label())
	fmt.Fprintf(out, "Recommended method here: %s\n", status.Recommended.Label())
	if !status.ADBFound {
		fmt.Fprintln(out, "adb: not found")
		fmt.Fprintf(out, "  %s.\n", capitalize(uc.ADBInstallGuidance()))
		fmt.Fprintln(out, "  Installing still works without adb: 'tamk install' serves the QR page on the local network.")
	} else {
		fmt.Fprintln(out, "adb: found")
		if logger.Verbose() && status.ADBPath != "" {
			fmt.Fprintf(out, "  path: %s\n", status.ADBPath)
			if status.ADBVersion != "" {
				fmt.Fprintf(out, "  %s\n", status.ADBVersion)
			}
		}
		if status.ListError != nil {
			fmt.Fprintf(out, "Devices: could not list (%v)\n", status.ListError)
		} else {
			renderDeviceList(out, status.Devices, uc.Platform())
		}
	}
	if status.Selected != "" {
		fmt.Fprintf(out, "Remembered device: %s ('tamk logs' and 'tamk install --adb' use it; 'tamk device use --clear' forgets it)\n", status.Selected)
	} else {
		fmt.Fprintln(out, "Remembered device: none (connect once and tamk remembers it)")
	}
	fmt.Fprintln(out, "All methods on every system: 'tamk device methods'")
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
		Short:   "List devices adb sees, with method and real state",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			devices, err := uc.List(ctx)
			if err != nil {
				return err
			}
			renderDeviceList(cmd.OutOrStdout(), devices, uc.Platform())
			return nil
		},
	}
}

// renderDeviceList prints one line per device: marker, serial,
// method, state, model, and what to do when it is not ready.
func renderDeviceList(out io.Writer, devices []usecase.DeviceInfo, platform usecase.DevicePlatform) {
	if len(devices) == 0 {
		fmt.Fprintln(out, "Devices: none connected")
		fmt.Fprintf(out, "  Recommended on %s: %s.\n", platform.Label(),
			usecase.RecommendedDeviceMethod(platform, usecase.PurposeConnect).Label())
		if platform == usecase.PlatformTermux {
			fmt.Fprintln(out, "  Pair wireless debugging to this same phone: 'tamk device pair <host:port>', then 'tamk device connect <host:port>'.")
		} else {
			fmt.Fprintln(out, "  Connect by USB ('tamk device connect --method usb'), start an emulator, or use Wi-Fi ('tamk device connect <host:port>').")
		}
		return
	}
	fmt.Fprintln(out, "Devices:")
	for _, d := range devices {
		marker := " "
		if d.Selected {
			marker = "*"
		}
		line := fmt.Sprintf("  %s %-28s %-9s %s", marker, d.Serial, d.Kind, d.State)
		if d.Model != "" {
			line += "  " + d.Model
		}
		fmt.Fprintln(out, line)
		if !d.Ready() {
			fmt.Fprintf(out, "      %s\n", d.StateHint())
		}
	}
	fmt.Fprintln(out, "  (* = remembered default for 'tamk logs' and 'tamk install --adb')")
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
			out := cmd.OutOrStdout()
			current := uc.Platform()
			fmt.Fprintf(out, "Connection methods by system (you are on %s):\n\n", current.Label())
			header := fmt.Sprintf("  %-10s", "method")
			for _, platform := range usecase.DevicePlatforms {
				header += fmt.Sprintf(" %-19s", platform.Label())
			}
			fmt.Fprintln(out, header)
			for _, method := range usecase.DeviceMethods {
				row := fmt.Sprintf("  %-10s", method)
				for _, platform := range usecase.DevicePlatforms {
					cell := "no"
					if usecase.DeviceMethodSupport(platform, method, usecase.PurposeConnect).Supported {
						cell = "yes"
					} else if method == usecase.MethodLocal && platform == usecase.PlatformTermux {
						cell = "install/logs file"
					} else if usecase.DeviceMethodSupport(platform, method, usecase.PurposeInstall).Supported {
						// lan everywhere and local in Termux
						// install without a connection; calling
						// that a plain "no" would hide the path.
						cell = "install only"
					}
					if usecase.RecommendedDeviceMethod(platform, usecase.PurposeConnect) == method {
						cell += " (recommended)"
					}
					row += fmt.Sprintf(" %-19s", cell)
				}
				fmt.Fprintln(out, row)
			}
			fmt.Fprintln(out)
			for _, method := range usecase.DeviceMethods {
				fmt.Fprintf(out, "  %-10s %s\n", method, method.Label())
			}
			fmt.Fprintln(out)
			fmt.Fprintln(out, "Notes:")
			fmt.Fprintln(out, "  - lan and local install without a connection ('tamk install' QR page; local opens it on the same phone in Termux). Neither can show logs: logs need usb, wifi, emulator, or the app's log file (--method local --source file).")
			fmt.Fprintln(out, "  - wifi pairs once on Android 11+ (wireless debugging); the pairing port and the connect port differ.")
			fmt.Fprintf(out, "  - Recommended on %s: connect/logs by %s, install by %s.\n",
				current.Label(),
				usecase.RecommendedDeviceMethod(current, usecase.PurposeConnect),
				usecase.RecommendedDeviceMethod(current, usecase.PurposeInstall))
			return nil
		},
	}
}

func newDeviceConnectCmd(uc *usecase.DeviceUseCase) *cobra.Command {
	var methodName, pairEndpoint string
	var attempts int
	var noSelect bool
	cmd := &cobra.Command{
		Use:   "connect [host:port | serial]",
		Short: "Connect a device by USB, emulator or Wi-Fi and remember it",
		Long: `Connect a device and remember it as the default for 'tamk logs'
and 'tamk install --adb'.

  tamk device connect --method usb
  tamk device connect --method emulator
  tamk device connect emulator-5554
  tamk device connect 192.168.0.10:37123
  tamk device connect 192.168.0.10:37123 --pair 192.168.0.10:40231

The Wi-Fi address is the connect address on the phone's wireless
debugging screen. With --pair, tamk pairs first using the pairing
address and the 6-digit code it asks at a masked prompt (never a
flag, never logged, never stored). Connect retries a few times
with a wait between attempts, then reports the reason and what to
check. Run without arguments on a terminal to be asked.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			method, err := usecase.ParseDeviceMethod(methodName)
			if err != nil {
				return err
			}
			if attempts < 1 || attempts > 5 {
				return fmt.Errorf("--attempts must be between 1 and 5 (retries are bounded on purpose)")
			}
			target := ""
			if len(args) > 0 {
				target = args[0]
			}
			// Interactive flow: no target and no method on a
			// terminal asks for the Wi-Fi address and, optionally,
			// the pairing address. Scripts get the usage error
			// from the use case instead of a hanging prompt.
			if target == "" && method == "" && stdinIsTerminal() {
				answer, err := ask("Wi-Fi connect address (host:port from the wireless debugging screen), empty for the recommended method here", "")
				if err != nil {
					return err
				}
				target = strings.TrimSpace(answer)
				if target == "" {
					method = usecase.RecommendedDeviceMethod(uc.Platform(), usecase.PurposeConnect)
				} else if pairEndpoint == "" {
					pairAnswer, err := ask("Pairing address if this device never paired (empty to skip)", "")
					if err != nil {
						return err
					}
					pairEndpoint = strings.TrimSpace(pairAnswer)
				}
			}
			pairCode := ""
			if pairEndpoint != "" {
				code, err := askPairingCode()
				if err != nil {
					return err
				}
				pairCode = code
			}
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			dev, err := uc.Connect(ctx, usecase.ConnectOptions{
				Method:       method,
				Target:       target,
				PairEndpoint: pairEndpoint,
				PairCode:     pairCode,
				Attempts:     attempts,
				NoSelect:     noSelect,
				Out:          cmd.OutOrStdout(),
			})
			if err != nil {
				return err
			}
			renderConnected(cmd.OutOrStdout(), dev, noSelect)
			return nil
		},
	}
	cmd.Flags().StringVar(&methodName, "method", "", "Connection method: usb, wifi, emulator (lan/local install without connecting; see 'tamk device methods')")
	cmd.Flags().StringVar(&pairEndpoint, "pair", "", "Pair first with this pairing host:port (the code is asked at a masked prompt)")
	cmd.Flags().IntVar(&attempts, "attempts", 3, "Wi-Fi connect attempts before giving up (1-5, with a wait between)")
	cmd.Flags().BoolVar(&noSelect, "no-remember", false, "Connect without remembering this as the default device")
	return cmd
}

func renderConnected(out io.Writer, dev usecase.DeviceInfo, noSelect bool) {
	name := dev.Serial
	if dev.Model != "" {
		name += " (" + dev.Model + ")"
	}
	fmt.Fprintf(out, "Connected to %s by %s: %s.\n", name, dev.Kind, dev.StateHint())
	if !noSelect {
		fmt.Fprintln(out, "Remembered as the default device: 'tamk logs' and 'tamk install --adb' use it now.")
	}
}

func newDevicePairCmd(uc *usecase.DeviceUseCase) *cobra.Command {
	return &cobra.Command{
		Use:   "pair [host:port]",
		Short: "Pair with wireless debugging (code asked at a masked prompt)",
		Long: `Pair this device with the phone's wireless debugging, once.
On the phone: Settings > Developer options > Wireless debugging >
Pair device with pairing code. Pass that screen's address; tamk
asks the 6-digit code at a masked prompt. There is no flag for the
code on purpose: it must not land in shell history, the process
list, logs or state files.

After pairing, connect to the address on the Wireless debugging
screen itself (a different port):
'tamk device connect <host:port>'.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			endpoint := ""
			if len(args) > 0 {
				endpoint = args[0]
			}
			if endpoint == "" {
				if !stdinIsTerminal() {
					return fmt.Errorf("which pairing address? Use 'tamk device pair <host:port>' with the address from the phone's 'Pair device with pairing code' screen")
				}
				answer, err := ask("Pairing address (host:port from the phone's pairing screen)", "")
				if err != nil {
					return err
				}
				endpoint = strings.TrimSpace(answer)
			}
			// Validate the address before asking the code, so a
			// mistyped address never costs a code entry (the code
			// changes when the pairing screen closes).
			if _, err := usecase.ParseDeviceEndpoint(endpoint); err != nil {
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
			defer cancel()
			if err := uc.Pair(ctx, endpoint, code); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Paired. Now connect to the address on the phone's Wireless debugging screen (a different port):")
			fmt.Fprintln(cmd.OutOrStdout(), "  tamk device connect <host:port>")
			return nil
		},
	}
}

// askPairingCode reads the code masked, like a password, and
// validates its shape without ever echoing it.
func askPairingCode() (string, error) {
	code, err := askSecret("Pairing code (6 digits from the phone):")
	if err != nil {
		if err == errPromptCanceled {
			return "", fmt.Errorf("pairing canceled")
		}
		return "", fmt.Errorf("pairing code required: enter the 6-digit code from the phone at the prompt")
	}
	return usecase.ValidatePairingCode(code)
}

func newDeviceDisconnectCmd(uc *usecase.DeviceUseCase) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "disconnect [host:port]",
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
		Use:   "use [host:port | serial]",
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
