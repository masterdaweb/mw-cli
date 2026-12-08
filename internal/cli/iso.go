package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/masterdaweb/mw-cli/internal/api"
	"github.com/spf13/cobra"
)

// instanceISOCmd: one of the account's ISOs in an instance's CD-ROM drive, to
// install a system of your own or boot a rescue tool (Vultr's "attach ISO").
func instanceISOCmd(a *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "iso <instance>",
		Short: "The ISO in an instance's drive: attach one to boot from it, detach it",
		Long: "Put one of your ISOs (`mw custom-images --kind iso`) in an instance's CD-ROM drive, and\n" +
			"say how it boots (`--boot`). A running instance is restarted to boot from it; one that is\n" +
			"off stays off. It is ejected on its own after a while, so a forgotten ISO does not boot again.",
		Example: "  mw instances iso web-1\n" +
			"  mw instances iso attach web-1 alpine-3.20 --boot iso_once\n" +
			"  mw instances iso attach web-1 virtio-win --boot disk\n" +
			"  mw instances iso detach web-1",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return a.showISO(cmd.Context(), args[0]) },
	}
	get := &cobra.Command{
		Use:   "get <instance>",
		Short: "What is in an instance's drive",
		Args:  cobra.ExactArgs(1),
		RunE:  func(cmd *cobra.Command, args []string) error { return a.showISO(cmd.Context(), args[0]) },
	}
	var boot, bootOrder string
	attach := &cobra.Command{
		Use:   "attach <instance> <iso>",
		Short: "Put an ISO in an instance's drive, and say how it boots",
		Long: "Put an ISO in an instance's CD-ROM drive. --boot says how it takes part in the boot:\n\n" +
			"  iso_once  the next start boots the ISO, later ones the disk. For installing a system:\n" +
			"            when the installer reboots, the instance comes back from the disk it installed to.\n" +
			"  iso       every start boots the ISO while it is attached (live CDs, rescue tools). The\n" +
			"            default when --boot is not given.\n" +
			"  disk      media only: it keeps booting from its disk; the ISO is there as a CD-ROM, for\n" +
			"            drivers and software. A running instance that already has a CD-ROM drive is\n" +
			"            not restarted.\n" +
			"  custom    the order given by --boot-order: device ids such as scsi0, virtio0, ide2,\n" +
			"            net0, first to boot first. Devices left out are not booted from.\n\n" +
			"A running instance is restarted to boot from the ISO; one that is off stays off.",
		Example: "  mw instances iso attach web-1 debian-13 --boot iso_once\n" +
			"  mw instances iso attach web-1 virtio-win --boot disk\n" +
			"  mw instances iso attach web-1 debian-13 --boot custom --boot-order ide2,scsi0",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			order, err := isoBootRequest(boot, bootOrder)
			if err != nil {
				return err
			}
			in, err := a.resolveInstance(ctx, args[0])
			if err != nil {
				return err
			}
			img, err := a.isoImage(ctx, args[1])
			if err != nil {
				return err
			}
			c, _ := a.Client()
			body := map[string]interface{}{"image_id": img.ID}
			// Left out when not given: the API's own default applies.
			if boot != "" {
				body["boot"] = boot
			}
			if order != nil {
				body["boot_order"] = order
			}
			var st api.ISOAttachment
			if err := c.Do(ctx, "POST", "/instances/"+in.ID+"/iso", nil, body, &st); err != nil {
				return notOffered(err, "Attaching ISOs from the API")
			}
			if a.JSON {
				return a.encode(st)
			}
			mode := firstNonEmpty(str(st.Boot), boot, "iso")
			fmt.Fprintf(a.Out, "ISO %s is in %s's drive. %s\n",
				firstNonEmpty(str(st.ImageName), img.Name), instanceLabel(in), isoBootSentence(mode, order))
			if mode == "disk" {
				fmt.Fprintf(a.Out, "A running instance that already had a CD-ROM drive was not restarted.\n")
			} else {
				fmt.Fprintf(a.Out, "If it was running it was restarted, and is booting now; if it was off, `mw instances start %s` boots it.\n", in.ID)
			}
			if st.EjectsAt != nil {
				fmt.Fprintf(a.Out, "It is ejected on its own at %s; `mw instances iso detach %s` ejects it sooner.\n", whenPtr(st.EjectsAt), in.ID)
			}
			return nil
		},
	}
	detach := &cobra.Command{
		Use:     "detach <instance>",
		Aliases: []string{"eject"},
		Short:   "Eject the ISO: the instance boots from its disk again",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			in, err := a.resolveInstance(ctx, args[0])
			if err != nil {
				return err
			}
			c, _ := a.Client()
			var st api.ISOAttachment
			if err := c.Do(ctx, "GET", "/instances/"+in.ID+"/iso", nil, nil, &st); err != nil {
				return notOffered(err, "Attaching ISOs from the API")
			}
			name := str(st.ImageName)
			ejected := st.Attached
			if st.Attached {
				err := c.Do(ctx, "DELETE", "/instances/"+in.ID+"/iso", nil, nil, nil)
				switch {
				case isNotFound(err):
					// Ejected meanwhile (or on its own): the drive is empty, as asked.
					ejected = false
				case err != nil:
					return notOffered(err, "Attaching ISOs from the API")
				}
			}
			if a.JSON {
				return a.encode(map[string]interface{}{"instance_id": in.ID, "ejected": ejected})
			}
			if !ejected {
				fmt.Fprintf(a.Out, "No ISO in %s's drive: nothing to eject.\n", instanceLabel(in))
				return nil
			}
			fmt.Fprintf(a.Out, "ISO %s ejected from %s: it boots from its disk again.\n", firstNonEmpty(name, "the"), instanceLabel(in))
			return nil
		},
	}
	attach.Flags().StringVar(&boot, "boot", "", "how the ISO boots: iso_once (install), iso (every start; the default), disk (media only), custom")
	attach.Flags().StringVar(&bootOrder, "boot-order", "", "with --boot custom: device ids, first to boot first (e.g. ide2,scsi0)")
	cmd.AddCommand(get, attach, detach)
	return cmd
}

func (a *App) showISO(ctx context.Context, ref string) error {
	in, err := a.resolveInstance(ctx, ref)
	if err != nil {
		return err
	}
	c, _ := a.Client()
	var st api.ISOAttachment
	if err := c.Do(ctx, "GET", "/instances/"+in.ID+"/iso", nil, nil, &st); err != nil {
		return notOffered(err, "Attaching ISOs from the API")
	}
	if a.JSON {
		return a.encode(st)
	}
	if !st.Attached {
		fmt.Fprintf(a.Out, "No ISO in %s's drive: `mw instances iso attach %s <iso>` puts one in.\n", instanceLabel(in), in.ID)
		return nil
	}
	var d detail
	d.add("Instance", instanceLabel(in))
	d.add("ISO", firstNonEmpty(str(st.ImageName), "—")+" "+parens(str(st.ImageID)))
	d.add("Attached", whenPtr(st.AttachedAt))
	d.add("Ejected on its own", whenPtr(st.EjectsAt))
	if b := isoBootState(st); b != "" {
		d.add("Boot", b)
	}
	d.after = append(d.after, fmt.Sprintf("`mw instances iso detach %s` ejects it: the instance boots from its disk again.", in.ID))
	return a.printDetail(st, d)
}

// isoImage finds one of the account's ISOs, ready to attach.
func (a *App) isoImage(ctx context.Context, ref string) (*api.CustomImage, error) {
	img, err := a.customImage(ctx, ref)
	if err != nil {
		return nil, notOffered(err, "Custom images from the API")
	}
	if img.Kind != "iso" {
		return nil, fmt.Errorf("%s is a disk image, not an ISO: `mw custom-images --kind iso` lists the ISOs", img.Name)
	}
	if final, ready := imageFinal(img.Status); !ready {
		if final {
			return nil, fmt.Errorf("ISO %s is %s: %s", img.Name, img.Status, firstNonEmpty(str(img.FailureReason), "it cannot be used"))
		}
		return nil, fmt.Errorf("ISO %s is not ready yet (%s): `mw custom-images get %s` says when it is", img.Name, img.Status, img.Name)
	}
	return img, nil
}

// isoBootModes are the API's values for `boot`, in the order --help lists them.
var isoBootModes = []string{"iso_once", "iso", "disk", "custom"}

// isoBootRequest checks --boot and --boot-order before anything is asked of
// the API, and returns the order to send (nil unless --boot custom).
func isoBootRequest(boot, bootOrder string) ([]string, error) {
	if boot != "" && !contains(isoBootModes, boot) {
		return nil, fmt.Errorf("--boot %s: say one of %s", boot, strings.Join(isoBootModes, ", "))
	}
	var order []string
	for _, id := range strings.Split(bootOrder, ",") {
		if id = strings.TrimSpace(id); id != "" {
			order = append(order, id)
		}
	}
	switch {
	case boot == "custom" && len(order) == 0:
		return nil, fmt.Errorf("--boot custom needs --boot-order: the devices to boot from, first to boot first (e.g. --boot-order ide2,scsi0)")
	case boot != "custom" && len(order) > 0:
		return nil, fmt.Errorf("--boot-order goes with --boot custom; the other modes set the order themselves")
	}
	return order, nil
}

// isoBootSentence says how the instance boots now that the ISO is in.
func isoBootSentence(mode string, order []string) string {
	switch mode {
	case "iso_once":
		return "Its next start boots the ISO; the ones after that, its disk."
	case "disk":
		return "It keeps booting from its disk; the ISO is there as a CD-ROM."
	case "custom":
		if len(order) > 0 {
			return "It boots in the order " + strings.Join(order, ", ") + "."
		}
		return "It boots in the order you gave."
	default:
		return "It boots from the ISO on every start, until you eject it."
	}
}

// isoBootState is the "Boot" line of `iso get`; empty from an API that does
// not say.
func isoBootState(st api.ISOAttachment) string {
	switch str(st.Boot) {
	case "iso_once":
		if st.BootOnceUsed != nil && *st.BootOnceUsed {
			return "once — used: it starts from its disk"
		}
		return "once — its next start boots the ISO"
	case "iso":
		return "every start, while attached"
	case "disk":
		return "media only — it boots from its disk"
	case "custom":
		return "a custom order"
	}
	return ""
}
