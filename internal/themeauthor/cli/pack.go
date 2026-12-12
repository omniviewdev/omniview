package cli

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

type archiveMember struct {
	name string
	data []byte
}

func packCommand() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "pack [path]",
		Short: "Build a theme-only plugin archive",
		Long: "Validate the plugin and write its manifest, declared families, README and license in the registry's .tar.gz format. " +
			"Packing does not publish the plugin. The plugin folder defaults to the current directory. Existing archives are not overwritten.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			input := readSource(pathArg(args), true)
			if len(input.findings) > 0 {
				return invalidSource(cmd, input.findings)
			}
			result, err := compileSource(cmd.Context(), input, false)
			if err != nil {
				return fail(statusFailure, "theme_pack_failed", err.Error())
			}
			if result.Failed() {
				return invalidSource(cmd, result.Findings)
			}
			destination := output
			if destination == "" {
				destination = input.owner + ".tar.gz"
			}
			if packErr := writeArchive(destination, input.archive); packErr != nil {
				return fail(statusFailure, "theme_pack_failed", packErr.Error())
			}
			if _, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Packed %q.\n", destination); writeErr != nil {
				return exit(statusFailure)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&output, "out", "o", "", "Archive path (default <plugin-id>.tar.gz)")
	return cmd
}

func writeArchive(path string, members []archiveMember) error {
	folder, name := filepath.Split(path)
	if name == "" {
		return errors.New("archive path must name a file")
	}
	if folder == "" {
		folder = "."
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, publicFileMode)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err == nil {
		err = archiveTo(file, members)
	}
	if archiveErr := errors.Join(err, file.Close()); archiveErr != nil {
		removeOwned(root, name, info)
		return archiveErr
	}
	return nil
}

func archiveTo(out io.Writer, members []archiveMember) error {
	compressed := gzip.NewWriter(out)
	archive := tar.NewWriter(compressed)
	var header tar.Header
	header.Typeflag, header.Mode = tar.TypeReg, publicFileMode
	for _, member := range members {
		header.Name, header.Size = member.name, int64(len(member.data))
		if err := archive.WriteHeader(&header); err != nil {
			return err
		}
		if _, err := archive.Write(member.data); err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return compressed.Close()
}
