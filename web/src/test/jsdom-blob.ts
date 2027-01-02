import { createRequire } from 'node:module'
import { Blob as NodeBlob, File as NodeFile } from 'node:buffer'

/**
 * Vitest 5.1.2 cannot read bytes out of a jsdom 31.3 Blob.
 *
 * jsdom 31.3 moved `implForWrapper` from `lib/generated/idl/utils.js` to
 * `webidl2js-api.js`. Vitest still looks in the old place, so
 * `URL.createObjectURL(blob)` and `new Request(url, { body: formData })`
 * throw `Vitest cannot read the bytes of a jsdom Blob`. Multipart uploads
 * never leave the client, which is why the import and bundle tests fail
 * with a generic "That request failed." rather than an MSW miss.
 *
 * Read the bytes ourselves and hand Node a body it already understands.
 * Drop this once Vitest ships the jsdom 31.3 lookup
 * (vitest-dev/vitest#12288).
 */

interface JsdomBlobImpl {
  _bytes?: Uint8Array
  _buffer?: Uint8Array
}

const require = createRequire(import.meta.url)

function loadImplForWrapper(): ((wrapper: object) => JsdomBlobImpl | undefined) | undefined {
  try {
    const loaded = require('jsdom/lib/generated/idl/webidl2js-api.js') as {
      implForWrapper?: (wrapper: object) => JsdomBlobImpl | undefined
    }
    return loaded.implForWrapper
  } catch {
    return undefined
  }
}

const implForWrapper = loadImplForWrapper()

function blobBytes(blob: Blob): Uint8Array | undefined {
  if (implForWrapper === undefined) {
    return undefined
  }
  try {
    const impl = implForWrapper(blob)
    return impl?._bytes ?? impl?._buffer
  } catch {
    return undefined
  }
}

function copyBytes(bytes: Uint8Array): Uint8Array<ArrayBuffer> {
  const copy = new Uint8Array(new ArrayBuffer(bytes.byteLength))
  copy.set(bytes)
  return copy
}

function toNodeBlob(blob: Blob): NodeBlob {
  const bytes = blobBytes(blob)
  if (bytes === undefined) {
    throw new TypeError('Could not read the bytes of a jsdom Blob')
  }
  const copy = copyBytes(bytes)
  if (blob instanceof File) {
    return new NodeFile([copy], blob.name, {
      type: blob.type,
      lastModified: blob.lastModified,
    })
  }
  return new NodeBlob([copy], { type: blob.type })
}

function concatBytes(chunks: Uint8Array[]): Uint8Array<ArrayBuffer> {
  const total = chunks.reduce((sum, chunk) => sum + chunk.byteLength, 0)
  const body = new Uint8Array(new ArrayBuffer(total))
  let offset = 0
  for (const chunk of chunks) {
    body.set(chunk, offset)
    offset += chunk.byteLength
  }
  return body
}

function serializeMultipart(form: FormData): {
  body: Uint8Array<ArrayBuffer>
  contentType: string
} {
  const boundary = `----blacklightForm${crypto.randomUUID().replaceAll('-', '')}`
  const encoder = new TextEncoder()
  const chunks: Uint8Array<ArrayBuffer>[] = []

  form.forEach((value, key) => {
    chunks.push(encoder.encode(`--${boundary}\r\n`))
    if (typeof value === 'string') {
      chunks.push(
        encoder.encode(`Content-Disposition: form-data; name="${key}"\r\n\r\n${value}\r\n`),
      )
      return
    }

    const filename = value instanceof File ? value.name : 'blob'
    const type = value.type === '' ? 'application/octet-stream' : value.type
    chunks.push(
      encoder.encode(
        `Content-Disposition: form-data; name="${key}"; filename="${filename}"\r\nContent-Type: ${type}\r\n\r\n`,
      ),
    )
    chunks.push(copyBytes(blobBytes(value) ?? new Uint8Array()))
    chunks.push(encoder.encode('\r\n'))
  })

  chunks.push(encoder.encode(`--${boundary}--\r\n`))
  return {
    body: concatBytes(chunks),
    contentType: `multipart/form-data; boundary=${boundary}`,
  }
}

function rewriteInit(init: RequestInit): RequestInit {
  const body = init.body
  if (body == null) {
    return init
  }
  if (body instanceof FormData) {
    const serialized = serializeMultipart(body)
    const headers = new Headers(init.headers)
    if (!headers.has('content-type')) {
      headers.set('content-type', serialized.contentType)
    }
    return { ...init, body: serialized.body as BodyInit, headers }
  }
  if (body instanceof Blob && blobBytes(body) !== undefined) {
    return { ...init, body: toNodeBlob(body) as unknown as Blob }
  }
  return init
}

function installJsdomBlobCompat(): void {
  if (implForWrapper === undefined) {
    return
  }

  const BaseRequest = globalThis.Request
  globalThis.Request = class extends BaseRequest {
    constructor(input: RequestInfo | URL, init?: RequestInit) {
      if (init !== undefined) {
        super(input, rewriteInit(init))
        return
      }
      super(input, init)
    }
  }

  const createObjectURL = URL.createObjectURL.bind(URL)
  URL.createObjectURL = (object: Blob | MediaSource): string => {
    if (object instanceof Blob && blobBytes(object) !== undefined) {
      return createObjectURL(toNodeBlob(object) as unknown as Blob)
    }
    return createObjectURL(object)
  }
}

// Install during module evaluation. `src/test/msw/handlers.ts` imports the API
// client, and openapi-fetch snapshots `globalThis.Request` inside
// `createClient()`. setupFiles load this module before the MSW server, so the
// snapshot has to see the rewritten constructor.
installJsdomBlobCompat()
