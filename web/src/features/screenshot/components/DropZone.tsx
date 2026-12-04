import { ImagePlus, Plus, X } from "lucide-react";
import { ui } from "../../../i18n";
import { Button } from "../../../components/ui/button";
import type { ImageInput } from "../hooks/useImageInput";

interface Props {
  image: ImageInput;
  hasMessages: boolean;
  streaming: boolean;
  onFile: (file: File) => void;
  onPick: () => void;
}

export default function DropZone({ image, hasMessages, streaming, onFile, onPick }: Props) {
  const { pendingImage, imageName, readingImage, dragging, setDragging, removeImage } = image;
  return (
    <div
      className={`drop-zone${dragging ? " drag-over" : ""}${pendingImage ? " has-image" : ""}${hasMessages ? " is-compact" : ""}`}
      onDragOver={(event) => {
        event.preventDefault();
        setDragging(true);
      }}
      onDragLeave={(event) => {
        if (
          !event.currentTarget.contains(
            event.relatedTarget as Node | null,
          )
        )
          setDragging(false);
      }}
      onDrop={(event) => {
        event.preventDefault();
        setDragging(false);
        if (event.dataTransfer.files[0])
          onFile(event.dataTransfer.files[0]);
      }}
    >
      {pendingImage ? (
        <div className="preview-wrap">
          <img
            className="preview-img"
            src={`data:${pendingImage.mediaType};base64,${pendingImage.data}`}
            alt={ui("图表预览", "Chart preview")}
          />
          <div className="shot-file-info">
            <span>{imageName}</span>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={ui("移除图片", "Remove image")}
              onClick={removeImage}
              disabled={streaming}
            >
              <X size={16} />
            </Button>
          </div>
        </div>
      ) : (
        <button
          type="button"
          className="shot-upload"
          onClick={onPick}
          disabled={streaming}
        >
          <span className="shot-upload-icon">
            {hasMessages ? (
              <Plus size={18} />
            ) : (
              <ImagePlus size={26} strokeWidth={1.5} />
            )}
          </span>
          <strong>
            {ui(
              readingImage
                ? "读取中…"
                : hasMessages
                  ? "添加图表"
                  : "上传图表",
              readingImage
                ? "Reading…"
                : hasMessages
                  ? "Add chart"
                  : "Upload chart",
            )}
          </strong>
          {!hasMessages && (
            <span>{ui("拖入或粘贴图片", "Drop or paste an image")}</span>
          )}
        </button>
      )}
      {!hasMessages && !pendingImage && (
        <small className="shot-file-types">
          {ui("PNG、JPEG、WebP、GIF，最大 5 MB", "PNG, JPEG, WebP, GIF, up to 5 MB")}
        </small>
      )}
    </div>
  );
}
