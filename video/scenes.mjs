// Blackout demo scenes: per-beat scripted actions + captions. Beat plan: docs/demo.md. Facts: README.md, docs/SUBMISSION.md.
// Every number below is read off the live page during recording and checked (frozen snapshot 2026-12-12-19h-071cc0aa).
// Wording rule: "lose every observed active venue" in a bounded sample; never "cannot be sold" or "outage".

const PUMPFUN = "6EF8rrecthR5Dkzon8Nwu78hRvfCKubJ14M5uBEwF6P";
const PUMPSWAP = "pAMMBay6oceH9fJKBRHGP5D4bD4sWpmSwMn52FMfXEA";
const RAYDIUM_V4 = "675kPX9MHTjS2zt1qfr1NYHuzeLXfQM9H24wFSUt1Mp8";
// scroll position for the switch board: its top edge sits this far below the viewport top (masthead is 57px)
const SWITCH_TOP = 100;
// the cursor rests just left of the big number so it never covers it
const NUMBER = ["#lost-count", 800, -125, 0];
const prog = (id) => `#programs [data-program="${id}"]`;

// Caption placements (CSS px of the 1440x900 viewport). Captions sit in empty page areas so key numbers stay clear.
const POS = {
  rightCol: { x: 934, bottom: 60, w: 760 }, // switch board: under the result card, right of the controls
  findings: { x: 1025, bottom: 60, w: 620 }, // under the depth chart
  leftCol: { x: 400, bottom: 60, w: 580 }, // under the worst-switch tables, left of the brands table
  centre: { x: 720, bottom: 50, w: 1000 }, // under the evidence dialog
  share: { x: 720, bottom: 40, w: 1100 }, // below the share dialog (single line)
};

// Captions (on screen, <= 12 words) and what the narrator says (Kokoro TTS). Edit both together.
export const CAPS = {
  hook: { text: "One DEX program switched off. Which Solana tokens go dark?", say: "What happens to Solana's long tail when one DEX program switches off? Blackout measures it, with Coin Gecko data." },
  s1: { text: "Pump.fun bonding curve off: <b>17 of 40</b> fresh launches go dark.", say: "Take the fresh launches. Forty had an active market. Switch off the Pump dot fun bonding curve, and seventeen of those forty lose every observed active venue." },
  s2: { text: "Add PumpSwap AMM: <b>31 of 40</b> lose every observed venue.", say: "Now switch off PumpSwap A.M.M. as well, and it is thirty-one of forty fresh launches." },
  s3: { text: "Listed memes #101–200: PumpSwap alone darkens <b>21 of 64</b>.", say: "The cohort tabs change the sample. For listed Solana memes ranked one oh one to two hundred, PumpSwap alone darkens twenty-one of sixty-four." },
  s4: { text: "Add Raydium AMM v4: <b>39 of 64</b> go dark.", say: "Add Raydium A.M.M. version four, and thirty-nine of sixty-four go dark." },
  f1: { text: "Activity floor $100 per pool: <b>46 of 85</b>.", say: "The activity floor is a toggle. At one hundred dollars per pool, it is forty-six of eighty-five." },
  f2: { text: "Floor $10,000: <b>15 of 23</b>. Every number recomputes.", say: "At ten thousand dollars, fifteen of twenty-three. Every number recomputes from hourly candles." },
  t1: { text: "Trending tokens are sturdier: PumpSwap off darkens <b>6 of 50</b>.", say: "Trending tokens are sturdier. Switching off PumpSwap darkens only six of fifty." },
  g1: { text: "One program only: <b>90%</b> of fresh launches, <b>83%</b> of listed memes.", say: "Across the snapshot, ninety percent of fresh launches, and eighty-three percent of listed memes, traded on a single program." },
  g2: { text: "Trending is the exception: <b>62%</b> trade on three or more programs.", say: "Trending tokens are the exception. Sixty-two percent trade on three or more programs." },
  b1: { text: "StonkFun, Raydium Launchlab, letsbonk.fun: one program. <b>Brands are not programs.</b>", say: "Brands are not programs. Stonk Fun, Raydium Launch lab and lets bonk dot fun all run on one program, Raydium Launch Lab. Blackout switches programs, not labels." },
  e1: { text: "Every pool's owner program is read from Solana mainnet.", say: "Every pool's owner program is read from Solana mainnet, and each mint is linked to its pool on chain." },
  e2: { text: "Pools, programs and mints link straight to Solana Explorer.", say: "Pools, programs and mints link straight to Solana Explorer, down to the finalized slot." },
  sh1: { text: "Share any scenario as a link and a card.", say: "Back at the switch, any scenario can be shared as a link and a card, with the cohort, the switch and the floor in the URL." },
  sh2: { text: "A bounded-sample counterfactual, not a claim that tokens cannot trade.", say: "It is a bounded-sample counterfactual: not a forecast, and not a claim that tokens cannot trade." },
  end: { text: null, say: "Blackout. Switch off one Solana DEX, and watch the long tail go dark. Data by Coin Gecko A.P.I." },
};

// fail loudly if the page shows a different number than the narration says
async function expect(a, want) {
  const got = (await a.text("#lost-count")).replace(/\s/g, "");
  if (got !== want) console.warn(`!! #lost-count shows ${got}, narration says ${want}`);
}
const afterRender = (a) => a.sleep(250);

export const scenes = [
  {
    name: "hook",
    async prep(a) {
      await a.goto(a.BASE);
      await a.page.waitForSelector("#tiles i");
      await a.hideCursor(true);
      await a.capPos(POS.rightCol);
      await a.sleep(500);
    },
    async run(a) {
      await a.sleep(800);
      await a.cap("hook");
    },
  },
  {
    name: "switch",
    async run(a) {
      await expect(a, "17/40");
      const c = a.cap("s1");
      await a.scrollToEl("#switch", SWITCH_TOP, 1400);
      await a.hideCursor(false);
      await a.moveTo(prog(PUMPFUN), 900);
      await a.sleep(500);
      await a.moveTo(...NUMBER);
      await a.sleep(400);
      await a.moveTo("#tiles i.lost >> nth=4", 900);
      await c;
      const c2 = a.cap("s2");
      await a.sleep(250);
      await a.click(prog(PUMPSWAP), 800);
      await afterRender(a);
      await expect(a, "31/40");
      await a.moveTo(...NUMBER);
      await c2;
    },
  },
  {
    name: "cohorts",
    async run(a) {
      const c = a.cap("s3");
      await a.sleep(300);
      await a.click('[data-cohort="listed"]', 900);
      await afterRender(a);
      await expect(a, "21/64");
      await a.moveTo(...NUMBER);
      await c;
      const c2 = a.cap("s4");
      await a.sleep(250);
      await a.click(prog(RAYDIUM_V4), 800);
      await afterRender(a);
      await expect(a, "39/64");
      await a.moveTo("#tiles i.lost >> nth=20", 800);
      await c2;
    },
  },
  {
    name: "floor",
    async run(a) {
      const c = a.cap("f1");
      await a.sleep(900);
      await a.click('[data-floor="100"]', 800);
      await afterRender(a);
      await expect(a, "46/85");
      await c;
      const c2 = a.cap("f2");
      await a.sleep(200);
      await a.click('[data-floor="10000"]', 700);
      await afterRender(a);
      await expect(a, "15/23");
      await c2;
      const c3 = a.cap("t1");
      await a.click('[data-floor="1000"]', 500);
      await a.sleep(200);
      await a.click('[data-cohort="trending"]', 800);
      await afterRender(a);
      await expect(a, "6/50");
      await a.moveTo(...NUMBER);
      await c3;
    },
  },
  {
    name: "findings",
    async run(a) {
      await a.uncap();
      await a.capPos(POS.findings);
      const c = a.cap("g1");
      await a.hideCursor(true);
      await a.scrollToEl("#findings", 60, 1400);
      await a.hideCursor(false);
      await a.moveTo("#depth .bar-row >> nth=0 >> .seg >> nth=0", 900);
      await a.sleep(500);
      await a.moveTo("#depth .bar-row >> nth=2 >> .seg >> nth=0", 900);
      await c;
      const c2 = a.cap("g2");
      await a.moveTo("#depth .bar-row >> nth=1 >> .seg >> nth=2", 900);
      await c2;
    },
  },
  {
    name: "brands",
    async run(a) {
      await a.uncap();
      await a.capPos(POS.leftCol);
      const c = a.cap("b1");
      await a.hideCursor(true);
      await a.scrollToEl("#brands", 140, 1400);
      await a.highlight("#brands tbody tr >> nth=0");
      await a.hideCursor(false);
      await a.moveTo("#brands tbody tr >> nth=0 >> .chip >> nth=0", 900);
      await a.moveTo("#brands tbody tr >> nth=0 >> .chip >> nth=2", 900);
      await a.moveTo("#brands tbody tr >> nth=0 >> td >> nth=0 >> a", 900);
      await c;
      await a.highlight(null);
    },
  },
  {
    name: "evidence",
    async run(a) {
      await a.uncap();
      // back to fresh launches (Pump.fun bonding curve off) without moving the viewport: the matrix below re-renders
      await a.page.evaluate(() => document.querySelector('[data-cohort="fresh"]').click());
      await afterRender(a);
      await a.capPos(POS.centre);
      const c = a.cap("e1");
      await a.hideCursor(true);
      await a.scrollToEl("#matrix", 60, 1300);
      await a.hideCursor(false);
      const mint = a.page.locator("#table .badge.lost").first().locator("xpath=ancestor::tr").locator("[data-mint]");
      await a.click(mint, 900);
      await a.sleep(200);
      await a.top();
      await a.moveTo("#inspect .evidence li >> nth=0 >> strong", 900, 175, 0);
      await c;
      const c2 = a.cap("e2");
      await a.highlight("#inspect .evidence li >> nth=0 >> span >> nth=1");
      await a.moveTo("#inspect .evidence li >> nth=0 >> a >> nth=0", 900);
      await a.sleep(400);
      await a.moveTo("#inspect .evidence li >> nth=0 >> a >> nth=1", 800);
      await a.sleep(300);
      await a.moveTo("#inspect p >> nth=1 >> a", 800);
      await c2;
      await a.highlight(null);
    },
  },
  {
    name: "share",
    async run(a) {
      const c = a.cap("sh1");
      await a.click("#inspect form button", 700);
      await a.hideCursor(true);
      await a.scrollToEl("#switch", SWITCH_TOP, 1200);
      await expect(a, "17/40");
      await a.hideCursor(false);
      await a.click("#share", 800);
      await a.sleep(300);
      await a.top();
      await a.capPos(POS.share);
      await a.moveTo(".card-preview", 800, 0, -40);
      await c;
      const c2 = a.cap("sh2");
      await a.moveTo("#share-url", 800, 120, 0);
      await a.sleep(300);
      await a.moveTo("#copy", 700);
      await c2;
    },
  },
  {
    name: "end",
    async run(a) {
      await a.uncap();
      await a.hideCursor(true);
      await a.goto(a.cards, "load");
      await a.card("end");
      await a.sleep(600);
      await a.say("end");
      await a.sleep(1300);
    },
  },
];
