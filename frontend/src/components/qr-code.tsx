import { useMemo } from 'react'
import QRCode from 'qrcode'

const QUIET = 2

type Name = { labelledBy: string; label?: undefined } | { label: string; labelledBy?: undefined }

/** A QR code drawn in the text colour on the page's own background, so it scans in both themes. */
export function QrCode({ text, labelledBy, label }: { text: string } & Name) {
  const code = useMemo(() => {
    const { size, data } = QRCode.create(text).modules
    let path = ''
    for (let y = 0; y < size; y++) {
      for (let x = 0; x < size; x++) {
        if (data[y * size + x]) path += `M${x} ${y}h1v1h-1z`
      }
    }
    return { path, size }
  }, [text])
  // Two modules of quiet zone around it, which scanners need to find the code.
  const view = `-${QUIET} -${QUIET} ${code.size + 2 * QUIET} ${code.size + 2 * QUIET}`
  return (
    <svg role="img" aria-labelledby={labelledBy} aria-label={label} viewBox={view} shapeRendering="crispEdges" className="size-40 shrink-0">
      <path d={code.path} fill="currentColor" />
    </svg>
  )
}
