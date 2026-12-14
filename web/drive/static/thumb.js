// Shrinks images off the main thread so scrolling stays smooth.

const WIDTH = 480, HEIGHT = 360; // covers a card on a high-density screen

self.onmessage = async ({ data: { id, source } }) => {
  try {
    let blob = source;
    if (typeof source === "string") {
      // The browser may hold a copy from an <img>, which isn't readable here.
      const res = await fetch(source, { cache: "reload" });
      if (!res.ok) throw new Error("HTTP " + res.status);
      blob = await res.blob();
    }
    const image = await createImageBitmap(blob);
    const scale = Math.min(1, Math.max(WIDTH / image.width, HEIGHT / image.height), 1600 / Math.max(image.width, image.height));
    const canvas = new OffscreenCanvas(Math.max(1, Math.round(image.width * scale)), Math.max(1, Math.round(image.height * scale)));
    const ctx = canvas.getContext("2d");
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
    image.close();
    self.postMessage({ id, thumb: await canvas.convertToBlob({ type: "image/webp", quality: 0.8 }) });
  } catch (err) {
    self.postMessage({ id, error: err.message });
  }
};
