# Design system

One set of tokens and components for every screen, so a new service or feature looks and behaves like the
rest of the app. The style is dark-first, dense, quiet and keyboard-first.

Code: tokens and `c-*` component classes at the end of `desktop/frontend/dist/styles.css`; the `UI.*`
helpers near the top of `desktop/frontend/dist/app.js`. Build screens from these. If something is missing,
add it here as a component, not as one-off CSS in a view.

## Tokens

The app and the website share one set of tokens: `design/tokens.json`. `node tools/build-tokens.mjs` turns it
into `tokens.css` for both (`desktop/frontend/dist/tokens.css`, `site/tokens.css`); `make lint` fails when they
are stale, when a text colour falls under 4.5:1 on any surface, or when a stylesheet uses a raw colour.

Three layers:

1. **Primitives**: raw values. Grays are pure neutrals named by OKLCH lightness × 1000 (`--gray-140` is
   lightness 0.14), plus blue (links, charts), amber (charts, warnings), green/red (status), eight git-lane
   hues and Valet's red.
   Components never use primitives directly.
2. **Themes**: roles mapped to primitives, for dark and light. `default` is the only theme today. Roles:
   `background` `window` `card` `popover` `muted` `hover` `accent` (selected-row wash) · `foreground`
   `text-secondary` `muted-foreground` `text-faint` (four text roles) · `primary` / `primary-foreground` (the
   main action: white on black in dark, black on white in light) · `secondary` · `brand` / `brand-foreground` (blue:
   links, badges, selection) · `border` `border-subtle` `input` `field` `ring` · `success`
   `warning` `danger` · `scrim` · `chart-1…5` · `lane-1…8` · `valet` `valet-text`.
3. **Scales**: `--space-1…16` (4 px grid), `--radius-sm` 4 · `--radius-md` 6 · `--radius` 8 (controls) ·
   `--radius-xl` 12 (cards, panels), `--font-sans` (Inter) and `--font-mono` (the system monospace), `--text-xs…4xl`,
   `--ease`, `--duration-fast` 120 ms, `--duration` 200 ms, `--shadow-sm` and `--shadow-overlay` (overlays
   only: depth comes from surface steps and hairlines).

The app keeps short aliases for the roles at the top of `styles.css` (`--panel`, `--line`, `--text-2`…), and
its own sizing tokens (`--s-*` spacing, `--fs-*` type, `--h-*` heights) near the end.

### Adding a theme, and customising

- **A new theme** is one more entry under `themes` with every role for dark and light (the build refuses a
  theme with a missing role or unreadable text). It's switched on with `data-palette="<name>"` on `<html>`;
  `data-theme="light|dark"` still picks the mode.
- **A person's own tweak** (say, a different brand colour) is an inline variable on `<html>`, like
  `style="--brand: …; --primary: …"`: every component follows, because components only read roles.
- Never hard-code a colour in a view or a stylesheet: if a role is missing, add it to the tokens.

## Components

| Component | Helper | When |
|---|---|---|
| Page | `.c-page`, `.pad` | a whole screen: the shared page edges |
| List on a page | `.flat` around `table.t` | rows across the full width, no box |
| Section header | `UI.section({title, note, right})` | every group on a page: a title, one plain sentence, actions on the right |
| Card | `UI.card({ic, title, tags, sub, status, body, foot, on})` | anything you can install, switch on or connect (add-ons, integrations, tunnels) |
| Status pill | `UI.status(state, label)` | the only way to show state: `on` Running, `off` Off/Stopped, `warn` Starting/attention, `err` problem, `busy` working |
| Tag | `UI.tag(text)` | licence, version, small facts |
| Key/value | `UI.kv(label, html)` | short facts inside cards and panels |
| Buttons | `UI.btn(label, {ic, kind, sm})`, `UI.iconBtn(ic, title)` | `primary` for the one main action, default for others, `ghost` for quiet ones, `danger` for destructive |
| Switch | `UI.toggle(on, attrs, label)` | on/off that applies immediately |
| Tabs | `UI.tabs(items, active, attr)` | switching between variants of the same content (Laravel / Node / Django …) |
| Code block | `UI.code(text)` | anything the user copies; always has a Copy button |
| Form field | `UI.field(label, control, hint)` | dialogs; the hint says what happens, in one line |
| Empty state | `emptyState({...})` + `startCards()` | when a list has nothing yet: what it is, the main action, and a few starting points |
| Places list | `.places` > `.prow` > `button.place` (`.place-i`, `.place-l`, `.place-s`, `.place-c`) | the short list of places in the project pane; `data-push="<id>"` opens a place as a page inside the pane |
| Requests list | `.rq-list` > `.rq` | the project's requests from the web server's own log; values in addresses are always hidden (`hideValues`) |
| Sub-page header | `subHeader(s, fr)` | the top of a drilled-in page: back arrow (`data-pback`), title, close; Esc and ⌘[ do the same |
| Back pill | `renderBackPill()` | "‹ Back to …" after a jump from the palette, a notification or a chip; returns to the exact origin |
| Needs attention | `attention(s)` | every problem of a project in one list, each with its fix button; absent when there are none |
| Long-operation toast | `longOp(label, run)` | imports, backups, installs, new worktrees: one progress toast with the time; errors stay until dismissed |
| Read-then-edit row | `srow(s, {f, label, value, ctl, plain, lock})` | a project setting shown as text that becomes a control on click; locked rows say why |

## Rules

- **Words:** short, plain sentences. Say what happens ("Emails your projects send stay here"), not what a
  feature is called. No jargon where a common word works. Run new copy through the Humanizer.
- **One primary action per card or dialog.** Destructive actions ask first and say exactly what is lost.
- **Installs and changes show the command first** (`brew install mailpit`), then run in the background with a log.
- **State is never colour alone:** the status pill always has a word.
- **Readable text:** every text role (`--text`, `--text-2`, `--muted-foreground`, `--faint`) reaches 4.5:1 on every surface it sits on, including `--active` rows, in both themes. Use `--faint` for the quietest text, never lower opacity. Scope rules for small parts (counts, hints) narrowly so they never recolour buttons or badges nearby (a `.vtabs button span` rule once turned the Filter badge grey).
- **Same order everywhere:** status → main action → secondary actions → icon actions (connect, options, log).
- **Responsive by region width**, not window width: the size observer in app.js adds `lt-<region>-<px>` classes
  (`panel`, `view`, `pm`) when a breakpoint is crossed; style with `.lt-view-720 .row …`. Don't use CSS container
  queries: WebKit re-checks them on every frame of a window resize, which made zooming lag (7 ms → 1 ms per frame
  after removing them). `make lint` rejects them. Cards wrap at 300 px; form fields stack under 600 px.
- **Accessibility:** every icon-only button has a title (becomes its accessible name); focus ring stays visible.

## Project pane and lists

Learned the hard way while redesigning the project pane; each rule has a test in `tests/ui/ui.spec.js` where it can.

- **Long names end in “…”, and the name goes last.** In a row the message or address gives way before the name; in a pane's title the name gives way before the page it is on.
- **Say each fact once.** If the header shows it (branch, PHP version, status), rows below don't repeat it; they
  say what the header doesn't. The Git row shows "1 change · ↑3 to push" or "Up to date", never the branch again;
  "PHP 8.5 · Apache" lives in the Settings row only. Before adding a label, check what the pane already shows.
- **One control per job.** The branch button in the header is also the worktree switcher (its menu lists
  worktrees first, then Git actions). Don't add a second switcher, bar or chip for the same thing.
- **One look for icons:** 16 px line icons in `--muted-foreground`, like the sidebar (`.nav a svg`), turning
  `--text` on hover. No coloured icon tiles, no filled badges behind icons: they clash with the rest of the app.
- **One density for rows:** list rows are 42 px with full-width `--line-soft` dividers, like the project list
  (`.row`). Places, settings rows and worktree rows follow it. No card backgrounds around lists inside a pane.
- **One left edge, one right edge.** Everything in a pane (title, header rows, lists, dividers) starts on the
  pane's left padding and ends on its right padding. Icon buttons at the right end cancel their inner padding
  (`margin-right: -6px`) so the icon, not the button box, meets the edge. Rows never add their own side padding
  inside a padded container. Test: "project pane: … share one left and one right edge" measures it to 2 px.
- **Drill in, and Back returns exactly.** The project pane is a header, "Needs attention" (only when something is
  wrong) and a short list of places; a place opens as a page inside the pane with `‹`, Esc, ⌘[ and the mouse back
  button returning to the same row, focus and scroll. Any jump to another view (palette, notification, a chip on a
  row) shows a "‹ Back to …" pill that returns to the exact origin. Never send someone somewhere without a way back.
- **Record where a click came from from the click itself**, not `document.activeElement`: WebKit (the macOS app)
  doesn't focus buttons on a mouse click, so focus-based "where did I come from" silently breaks there while
  Chromium tests pass. Re-renders keep focus on the same item (`focusKey`).
- **Give a component its own class prefix** (`.place-*`, `.wt-*`, `.gl-*`). A short shared name pulls in another
  component's styles: place labels reused `.pl` from the progress steps and grew a connector line under each row.
- **Problems sit with their fix:** each item in "Needs attention" has its button next to it (Switch to PHP 8.3,
  Use https://…, Install). Nothing else in the pane repeats the warning.
- **Lists show status once and facts quietly.** In the project list the ring is the status (running, off,
  needs attention, starting), with the reason in its tooltip; no status chips ("Healthy", "Needs attention").
  The facts are one muted line of plain text joined by dots (`redesign · PHP 8.5 · shop`), no bordered pills;
  small marks (Valet, the git host icon) stay muted. On hover or keyboard focus the row's actions take that
  line's place, so nothing shifts.
- **Pages share one left edge:** the page title, section titles and list text all start 20 px in (12 px in a narrow
  window). Lists on a page use `.flat`: full-width dividers, 42 px rows, no box. Inside one, a status is a dot and a word
  without a coloured pill. Cards are for things you switch on, install or connect.
- **A fix has one button.** If a card at the top offers it, the lists below don't offer it again.
- **Nothing moves** when a scrollbar, a hover or an editor appears. A list that can scroll keeps room for its scrollbar;
  a cell's editor lies on top of the cell, with the same text position and a full border.
- **Sidebar rows end at one right edge.** The count sits there; on hover the chevron takes the count's place. A row
  without a count has its chevron at the same spot.
- **Check in WebKit at a real window size** (about 1200 × 760). WebKit ignores `height: 100%` in some flex children, so
  a page can scroll as a whole while Chromium scrolls only the list: test which element scrolls.
- **Request cards ask one plain question.** "Claude Code wants to delete database shop", then only what the sentence
  doesn't say: whether it can be undone, the exact request as plain lines, one short note. No box inside the card, no
  code names for a program that wants to connect, and never the past tense for something not done yet (`wantsTo`).
- **Text fields in the app:** add `writingsuggestions="false"` to fields where predictions get in the way (commit
  messages, code, keys). macOS may still show its own Writing Tools button on focused text; that's the system.

## Website (public pages)

These apply to `site/` only; the app keeps its own rules above.

- **Buttons are fully rounded** (`border-radius: 999px`). The app's buttons keep the 6px control radius.
- **Product screenshots use the full container width** (the `.wrap`, 1120px), with no scale or scroll effects.
- **Nested corners line up**: an image's radius is its frame's radius minus the frame's border and padding
  (hero 22 → 13, section screenshots 16 → 9). No fades or gradients over screenshots.
- **Figures sit only beside section headings** (Hairline, `site/vendor/hairline.js`), one per section, matching
  what the section is about, with no read-out text. Feature items use a line icon in a 40px framed square (Lucide,
  1.5 stroke, from `site/icons.svg`, built by `tools/build-site-icons.mjs`); the item figures they replaced are
  kept as comments in the page.
- **Feature lists fill their grid evenly**: six items in three columns, four in four. Each item is an icon, a `<b>`
  title and a `<span class="pt-d">` description; a subgrid lines up titles and descriptions across the row. Descriptions are one idea,
  55 to 80 characters, and every public text goes through the humanizer before it's written.
- **Text uses the type styles only** (`font: var(--type-…)`), in Inter: display 48/1.1 semibold (hero, big
  numbers), headline-lg 36/1.15 semibold (section titles), headline-md 24/1.25 medium, body-lg 18/1.6 (leads, item
  titles in medium), body-md 16/1.6 (body), body-sm 14/1.5 (notes, tables, footer), label-md 14/1.4 medium (buttons,
  nav, column heads), mono 13/1.5. On phones the display steps down to headline-lg. `make lint` rejects a typed size.
- **Spacing uses the space steps only**: `--space-1` 4, `--space-2` 8, `--space-4` 16, `--space-6` 24, `--space-8` 32,
  `--space-12` 48, `--space-16` 64, and multiples of `--space-section` (64) between sections. 1 to 3px nudges inside
  small controls are fine. `make lint` rejects any other typed padding, margin or gap, inline styles included.
- Colours come from `tokens.css`, the same tokens as the app.

