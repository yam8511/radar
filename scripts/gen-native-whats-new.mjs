// Writes the native desktop's copy of the What's New notes from the web UI's
// releaseNotes.ts. Run it after editing the notes:
//   node scripts/gen-native-whats-new.mjs
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..')
const source = fs.readFileSync(path.join(root, 'web/src/components/whats-new/releaseNotes.ts'), 'utf8').replaceAll('\r\n', '\n')
const marker = 'export const RELEASE_NOTES: ReleaseNotes[] = '
const start = source.indexOf(marker)
const end = source.indexOf('\n]\n', start)
if (start < 0 || end < 0) throw new Error('RELEASE_NOTES not found in releaseNotes.ts')
const literal = source.slice(start + marker.length, end + 2).replace(/^(\s*icon: )(\w+),$/gm, "$1'$2',")
const notes = new Function(`return ${literal}`)()
fs.writeFileSync(path.join(root, 'internal/nativeui/whatsnew.json'), JSON.stringify(notes, null, 2) + '\n')
console.log(`Wrote ${notes.length} releases to internal/nativeui/whatsnew.json`)
