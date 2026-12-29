/** The largest image the host takes. */
export const IMAGE_LIMIT = 256 * 1024;

export async function base64Of(file: File): Promise<string> {
  let binary = '';
  for (const byte of new Uint8Array(await file.arrayBuffer())) {
    binary += String.fromCharCode(byte);
  }

  return btoa(binary);
}
