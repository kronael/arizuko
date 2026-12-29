# Debug a web app through Playwright

Use this for timed interactions, request events or heap samples. In a
scratch directory, run `npm install playwright`. Use the image's Chromium
through `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH`. Put `debug.mjs` beside the
installed package and run `node debug.mjs <url> <ready-selector>`.

```js
import { chromium } from 'playwright'
const [url, ready] = process.argv.slice(2)
const browser = await chromium.launch({
  executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH,
})
try {
  const page = await browser.newPage()
  const requests = []
  page.on('console', message => console.log(message.type(), message.text()))
  page.on('pageerror', error => console.error(error.message))
  page.on('request', request => requests.push(request.url()))
  await page.goto(url)
  await page.waitForSelector(ready)
  const before = requests.length
  await page.mouse.wheel(0, 1200)
  console.log('requests during interaction', requests.slice(before))
} finally {
  await browser.close()
}
```

Wait for the result of the actual interaction before comparing counts.
Filter requests to the API of interest. For memory use a CDP session with
`Performance.enable` and sample `JSHeapUsedSize` from
`Performance.getMetrics` after repeated runs of the same route and fixture.
A rising sample alone does not establish a leak. Verify that the served
build includes the change before comparing measurements.
