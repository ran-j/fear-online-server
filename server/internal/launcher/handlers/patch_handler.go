package launcher

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"go-service-template/internal/assets"

	"github.com/gofiber/fiber/v2"
)

const (
	emptyContentsList  = `<?xml version="1.0" encoding="utf-16"?>` + "\n" + `<FileDataList/>`
	emptyDeleteList    = `<?xml version="1.0" encoding="utf-16"?>` + "\n" + `<DeleteList/>`
	optionPatchListCSV = "MapIndex,FileName,MapRecord,FileSize,FileTime\r\n"
	langBannerCSV      = "[Default]\r\nbannerpath01=\r\n"
)

func (h *Handler) PatchFile(c *fiber.Ctx) error {
	relativePath := c.Params("*")
	requested := strings.ToLower(path.Base(relativePath))
	switch requested {
	case "config.xml", "config_t.xml":
		return h.ConfigXML(c)
	case "contentslist.xml":
		return sendUTF16XML(c, emptyContentsList)
	case "deletelist.xml":
		return sendUTF16XML(c, emptyDeleteList)
	case "prerequisitelist.xml", "steam_prerequisitelist.xml":
		return h.sendPatchAsset(c, "public/LivePatch/PrerequisiteList.xml", "text/xml; charset=utf-16")
	case "optionpatchlist.csv":
		return c.Type("csv").SendString(optionPatchListCSV)
	case "langbanner.csv":
		return c.Type("txt").SendString(langBannerCSV)
	}
	// The Windows launcher can request packages using the installed file's casing.
	const packagePrefix = "clientfear/prerequisite/"
	lowerPath := strings.ToLower(path.Clean(relativePath))
	if strings.HasPrefix(lowerPath, packagePrefix) && strings.HasSuffix(lowerPath, ".pd") {
		return h.sendPatchAsset(c, "public/LivePatch/ClientFear/Prerequisite/"+strings.TrimPrefix(lowerPath, packagePrefix), "application/octet-stream")
	}
	return h.sendPatchAsset(c, path.Join("public/LivePatch", relativePath), "")
}

func (h *Handler) sendPatchAsset(c *fiber.Ctx, name, contentType string) error {
	if handled, err := h.sendPatchOverlay(c, name, contentType); handled {
		return err
	}
	data, err := assets.FS.ReadFile(name)
	if err != nil {
		h.logger.Info("launcher patch file not found: " + name)
		return c.SendStatus(fiber.StatusNotFound)
	}
	if contentType != "" {
		c.Set(fiber.HeaderContentType, contentType)
	}
	return c.Send(data)
}

func (h *Handler) sendPatchOverlay(c *fiber.Ctx, name, contentType string) (bool, error) {
	if h.config == nil || h.config.PatchOverlayDir == "" {
		return false, nil
	}
	rel := strings.TrimPrefix(name, "public/LivePatch/")
	isPackage := strings.HasPrefix(rel, "ClientFear/Prerequisite/") && strings.HasSuffix(rel, ".pd")
	if rel != "PrerequisiteList.xml" && !isPackage {
		return false, nil
	}
	if !fs.ValidPath(rel) || strings.ContainsAny(rel, `\:`) {
		return true, c.SendStatus(fiber.StatusNotFound)
	}

	file, err := os.Open(filepath.Join(h.config.PatchOverlayDir, filepath.FromSlash(rel)))
	if errors.Is(err, fs.ErrNotExist) && isPackage {
		return false, nil
	}
	if err != nil {
		h.logger.Error("failed to open launcher overlay file " + rel)
		return true, c.SendStatus(fiber.StatusInternalServerError)
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || int64(int(info.Size())) != info.Size() {
		_ = file.Close()
		h.logger.Error("invalid launcher overlay file " + rel)
		return true, c.SendStatus(fiber.StatusInternalServerError)
	}
	c.Set(fiber.HeaderContentType, contentType)
	// Fiber owns and closes the stream after writing the response.
	return true, c.SendStream(file, int(info.Size()))
}

func sendUTF16XML(c *fiber.Ctx, xml string) error {
	c.Set(fiber.HeaderContentType, "text/xml; charset=utf-16")
	return c.Send(utf16LEWithBOM(xml))
}

func utf16LEWithBOM(s string) []byte {
	encoded := utf16.Encode([]rune(s))
	buf := make([]byte, 0, 2+len(encoded)*2)
	buf = append(buf, 0xff, 0xfe)
	for _, unit := range encoded {
		buf = append(buf, byte(unit), byte(unit>>8))
	}
	return buf
}
