import { useState, type MutableRefObject } from "react";
import { ui } from "../../../i18n";

export type ImageData = { mediaType: string; data: string };

const IMAGE_TYPES = new Set([
  "image/png",
  "image/jpeg",
  "image/webp",
  "image/gif",
]);
const MAX_IMAGE_BYTES = 5 * 1024 * 1024;

interface Options {
  streaming: boolean;
  mounted: MutableRefObject<boolean>;
  imageReader: MutableRefObject<FileReader | null>;
  setInputError: (message: string) => void;
  setInputMode: (mode: "image" | "data") => void;
}

// The pending chart image: file picker, drop and paste, validated and read as base64.
export function useImageInput({ streaming, mounted, imageReader, setInputError, setInputMode }: Options) {
  const [pendingImage, setPendingImage] = useState<ImageData | null>(null);
  const [imageName, setImageName] = useState("");
  const [readingImage, setReadingImage] = useState(false);
  const [dragging, setDragging] = useState(false);

  function processImageFile(file: File) {
    if (streaming) return;
    if (!IMAGE_TYPES.has(file.type)) {
      setInputError(
        ui(
          "请选择 PNG、JPEG、WebP 或 GIF 图片。",
          "Choose a PNG, JPEG, WebP or GIF image.",
        ),
      );
      return;
    }
    if (!file.size || file.size > MAX_IMAGE_BYTES) {
      setInputError(
        ui("图片大小须在 5 MB 以内。", "Images must be within 5 MB."),
      );
      return;
    }
    imageReader.current?.abort();
    setReadingImage(true);
    const reader = new FileReader();
    imageReader.current = reader;
    reader.onload = () => {
      if (
        !mounted.current ||
        imageReader.current !== reader ||
        typeof reader.result !== "string"
      )
        return;
      setReadingImage(false);
      setPendingImage({
        mediaType: file.type,
        data: reader.result.split(",")[1],
      });
      setImageName(file.name);
      setInputMode("image");
      setInputError("");
    };
    reader.onerror = () => {
      if (mounted.current) {
        setReadingImage(false);
        setInputError(
          ui(
            "图片读取失败，请重新选择。",
            "Unable to read the image. Choose it again.",
          ),
        );
      }
    };
    reader.readAsDataURL(file);
  }
  function removeImage() {
    imageReader.current?.abort();
    setReadingImage(false);
    setPendingImage(null);
    setImageName("");
    setInputError("");
  }
  function handlePaste(event: React.ClipboardEvent) {
    const file = [...event.clipboardData.items]
      .find((item) => item.kind === "file" && item.type.startsWith("image/"))
      ?.getAsFile();
    if (file) {
      event.preventDefault();
      processImageFile(file);
    }
  }

  return { pendingImage, setPendingImage, imageName, setImageName, readingImage, dragging, setDragging, processImageFile, removeImage, handlePaste };
}

export type ImageInput = ReturnType<typeof useImageInput>;
