export type LogChunkResult = {
  lines: string[];
  remainder: string;
};

/**
 * Websocket text frames don't necessarily land on line boundaries, so we
 * buffer the trailing partial line across chunks. `remainder` is the
 * still-incomplete tail to prepend to the next chunk.
 */
export function ingestLogChunk(remainder: string, chunk: string): LogChunkResult {
  const combined = remainder + chunk;
  const parts = combined.split("\n");
  const newRemainder = parts.pop() ?? "";
  return { lines: parts, remainder: newRemainder };
}

export function logMessage(line: string): string {
  if (!line.startsWith("{")) return line;
  try {
    const parsed = JSON.parse(line);
    const message = parsed?.message ?? parsed?.msg;
    return typeof message === "string" ? message : line;
  } catch {
    return line;
  }
}
