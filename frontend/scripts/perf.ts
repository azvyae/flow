// Runs the Songs scrolling measurement (?perf=songs) in headless Chrome and prints
// window.__perf. This is a first reading only: the target that counts is WebKitGTK inside
// the app on the reference laptop, which has to be measured there.
import { withChrome } from './chrome';

const result = await withChrome(async (page) => {
  await page.open('/?perf=songs&os=linux&theme=light#/library/songs');
  await page.until('window.__perf', 30_000);
  return page.evaluate(`window.__perf`);
});
console.log(JSON.stringify(result));
