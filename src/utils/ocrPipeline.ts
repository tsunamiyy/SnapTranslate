import {
  Service,
  type TranslationRecord,
} from "../mygo";

export interface SmartTranslateOptions {
  sourceLang?: string;
  targetLang?: string;
  engineOverride?: string;
  ocrEngineOverride?: "" | "ppocrv6" | "windows" | "rapidocr" | "vision";
  saveToHistory?: boolean;
  focusMain?: boolean;
}

/**
 * Unified screenshot translation entry point shared across Overlay, MainStudio, and PinWindow.
 * Uses native Windows offline OCR by default, or Vision LLM when selected.
 */
export async function translateImageSmart(
  imageDataUrl: string,
  opts: SmartTranslateOptions = {}
): Promise<TranslationRecord | null> {
  const cfg = await Service.getConfig();
  const ocrMode = opts.ocrEngineOverride || cfg.ocrEngine || "windows";

  const sourceLang = opts.sourceLang ?? "";
  const targetLang = opts.targetLang ?? "";
  const engineOverride = opts.engineOverride ?? "";
  const saveToHistory = opts.saveToHistory ?? true;
  const focusMain = opts.focusMain ?? false;

  if (ocrMode === "vision") {
    return Service.translateImageWithVision({
      imageDataUrl,
      sourceLang,
      targetLang,
      engineOverride,
      saveToHistory,
      focusMain,
    });
  }

  return Service.translateImage({
    imageDataUrl,
    sourceLang,
    targetLang,
    engineOverride,
    saveToHistory,
    focusMain,
  });
}
