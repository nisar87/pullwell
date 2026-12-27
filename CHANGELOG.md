# Changelog

## 0.18.1 (2026-12-27)

- **Google Photos, Google Takeout and other downloads behind a sign-in** came out as a small web page instead of the zip,
  with the note "This looks like a web page, not a file", and the browser's own download was cancelled. Pullwell now asks
  the website first: when it gets a sign-in page, an error or no answer instead of the file, the browser, which is signed
  in, simply goes on with its download. This works with the browser extension you already have.
- Extension (with the next version from the store): when the file itself lies on another address that needs no sign-in,
  Pullwell takes it from there. An orange **B** on the extension's button means that the browser downloads this one.

## 0.18.0 (2026-12-25)

Failed downloads now say why and offer the fix, and nothing you downloaded, and no login, gets lost or sent to the
wrong place.

### Easier to use

- **A failed download shows the reason in the list** and offers what helps: **Try again**, **Paste a new link…**,
  **Add a login…**, **Change folder…** or **Start over…**. What is already downloaded is kept and moves along.
- **Adding links:** a mistyped link no longer closes the box and loses your text, `www.example.com/file.zip` works without
  `https://`, lines that cannot be used stay in the box, and the list scrolls to the new download.
- **Options:** a folder you typed no longer disappears when you change another setting, and Folders, Queues and Logins bring
  you back to Options.
- **Connecting a browser** says when it worked, and the code lasts 10 minutes and renews itself.
- **"Resume all in this queue"** on a queue that was not saved yet restarted the main queue. It now waits for you to save.
- Clearer, shorter texts and one name for each thing: Queues, Find links, Finished, Failed.
- Sizes are counted like in Windows Explorer everywhere (1 MB = 1024 KB).
- Long menus stay under their title in a low window.
- Urdu: many messages that were still in English are translated, and sizes, times, links and paths read in the right order.
- Extension: page videos and the permission button come first in the popup (with the next version from the store).

### Safety

- **Logins stay with their website.** When a download link led on to another website, Pullwell also sent it the cookies
  and the password of the first one. Now they go only to the website they were given for, and never from https to http.
  This also holds when a download moves on to a mirror.
- **An expired link no longer destroys the unfinished file.** Pressing Resume on an expired link could replace the part
  already downloaded with the website's sign-in page and call it finished. Now the download stops, says why, and keeps
  what you have. Give it a new link to continue, or choose **Start over…**.
- **The download list and the settings cannot be wiped.** On a full disk the list could be saved as an empty file. It is
  now written completely before it replaces the old one, and a copy of the last good version is kept and used if the file
  is ever damaged.
- **Downloads survive an outage.** They gave up after about 5 minutes without internet. Now they keep trying for up to 24
  hours, and the count starts again whenever a download gets further. Resume tries a waiting download at once.
- Links to a website that does not answer no longer hold up the downloads after them in the list.
- Web videos: a sign-in page sent instead of a piece of the video is no longer saved into it. If a video site keeps its
  playlist and its pieces on two names of its own (such as `play.` and `cdn.`) and wants the login on both, the download
  can be refused for now; `www.` works.
- Loading a saved list keeps finished downloads finished; "Resume all" used to download them all again.
- Torrent files and lists larger than about 700 KB can be added.
- "Show a finished download" could, now and then, show nothing or an older file.
- A "finished" or "checksum" notification could, rarely, show the wrong name.
- Uninstall, told to delete the list and settings too, could leave them behind when Windows still held a file. It now keeps
  trying for 2 minutes.
- A login you change or remove in Options is changed or removed at once for the downloads already in the list, and the old
  one is also taken out of the backup copies.

## 0.17.4 (2026-12-03)

- **Connections you choose are used.** A big file used to open 8 connections and add more only while the speed kept
  rising, so 12 or 16 set in Options or in a download's Properties still showed 8. Now a number set in Properties
  opens that many connections at once and keeps them (only a website refusing with "too many requests" lowers it), and
  the number in Options → Connection → Connections per download is the start for big files when it is above 8.
- Changing Connections in a running download's Properties takes effect at once; before, it waited for the next
  pause and resume.
- Options → Connection no longer offers 24 and 32 connections: they were never accepted (the limit is 16) and fell
  back to 8 without saying so.

## 0.17.3 (2026-12-02)

- Options → Updates → **Check now** now shows that it is working: the button is disabled and says "Checking…" for a
  moment, then the page and a message say what was found: "You already have the newest version.", "A new version is
  ready to install." or "Could not check for updates. Check your internet connection and try again.". The button is
  ready again afterwards.

## 0.17.2 (2026-12-01)

- Facebook and Instagram videos: the video button could send one small piece of the video (a link with `bytestart` and
  `byteend`), which downloaded as a few hundred KB file with no header that no player can open. Pullwell now cuts those
  two values out of Facebook and Instagram links, so the server sends the whole stream. Facebook keeps picture and
  sound in separate streams, so the file has the picture and may have no sound.

## 0.17.1 (2026-11-25)

- **Connect a browser** has an **Add to Edge** button next to **Add to Chrome**; it opens the extension's page in
  Microsoft Edge Add-ons. The update dialog has a button for each store.
- The browser starter trusts the Edge Add-ons copy of the extension (it has an address of its own), so an Edge
  install connects by itself like the Chrome one.

## Unreleased

- Windows shutting down, restarting or signing out is now recorded as such, so problem reports no longer count it as
  "the last run did not end by itself". All 3 reporting installs showed one such run each, with no crash text.
- Problem reports now name a site's refusal of a browser download "site-refused" (it was logged as an unknown error) and
  count how often the same link comes again within a minute, so a retry loop can be told from many links. Seen on 1 of
  2 installs; no change in behaviour.

## 0.17.0 (2026-11-20)

The browser connects by itself: no pairing code to type.

- The extension asks Pullwell's browser starter (the native messaging channel added in 0.14.0) for its token. The
  browser itself says which extension is asking, and only Pullwell's own extension (and ones you paired by code
  before) is given one. A key in Pullwell's data folder, which only the starter reads, protects the pairing door; web
  pages and extension pages cannot use it. A lost or forgotten pairing is replaced the next time the popup opens.
- When 8 browsers are listed, a new one replaces the one used longest ago instead of being refused.
- **Connect a browser** now says the extension connects by itself; the code is shown for browsers without the starter
  (Firefox by hand, or a Pullwell that was never opened). The extension's own files changed for this; they reach
  Chrome through the next store version, and the "newer extension" notice stays off until that is out.

## 0.16.1 (2026-11-20)

- Options → Browser no longer fills up with "A newer extension is available" rows. Every reinstall and new pairing used
  to add another entry, and the old ones (which never report a version) were always counted as out of date. Pairing a
  browser now replaces its old leftovers, and a browser that says nothing about its version and has not been used for
  a week shows "Not used for a while." and no longer triggers the banner. Remove such rows with Disconnect.

## 0.16.0 (2026-11-20)

The browser extension is now in the Chrome Web Store, and Pullwell points to it.

- **Connect a browser** has an **Add to Chrome** button that opens the store page (it also works for Edge and Brave),
  then the same pairing code as before. Saving the zip and loading it by hand moved under "Another browser, such as
  Firefox, or adding it by hand".
- The browser starter (0.14.0) trusts the store's copy of the extension from the first click, so a store install can
  start Pullwell at once.
- The "newer extension" dialog says that store copies update by themselves and has a button for the store page.
- The extension files are unchanged, so nobody gets a "newer extension" notice from this release.

## 0.15.1 (2026-11-18)

- Uninstall now also removes the browser starter that 0.14.0 added (its registry entries for Chrome, Edge, Brave,
  Chromium and Firefox, and its two manifest files), and the starter is no longer written while Uninstall runs
  (it could put a file back into the data folder that was just removed). The Windows test checks both.

## 0.15.0 (2026-11-18)

Pullwell now tells you when the browser extension is out of date.

- The extension reports its version to Pullwell. When a connected browser runs an older extension than the one that
  comes with Pullwell (or an extension from before 0.15.0, which reports nothing), the main window shows a banner
  "A newer browser extension is available" with **Get the new extension** and **Later**, and Options → Browser
  names the extension version of each connected browser with the same button.
- The button opens the steps: save the zip, unzip it over the old folder, reload it in `chrome://extensions` (it
  stays connected). A browser that got the extension from a store updates it by itself after the store approves it.
- "Later" hides the banner until the next newer extension. Urdu is translated.
- New test suite `extupdate` (banner, button, steps, "Later" that survives a restart, Options, Urdu).

## 0.14.1 (2026-11-18)

- Fixed the extension's popup opening as a narrow sliver (about 170 px) in Chrome, with the title and the options
  squeezed into a few words per line. It is 350 px wide again. The cause was a width rule that depends on the
  popup's own window, which only shows in a real popup and not in a browser tab, so the earlier tests missed it.
  A new test (`scripts/uitest/popup_window_check.mjs`) now opens the real popup in every state and both colour
  schemes and checks its size, and it runs on the Windows runner for every change.
- Extension 1.1.1: only this fix. **Update the extension** (the store version updates by itself after review).

## 0.14.0 (2026-11-18)

The browser starts Pullwell by itself, like IDM. You no longer have to keep it open.

- Every time Pullwell runs it registers a small starter for Chrome, Edge, Brave, Chromium and Firefox (current user
  only, no administrator rights, works for a copy that was never installed, and follows the program when moved).
  When a big download is clicked, or the extension's popup is opened, and Pullwell is closed, the browser starts it in
  the notification area and it takes the download over. Several browsers or downloads at once never start two copies.
- Closing Pullwell from the tray menu keeps it closed: the extension's background checks never start it, only a
  download or the popup does.
- Extension 1.1.0: a fixed address for Chrome and Edge (so the starter can trust it), the permission to talk to the
  starter, and a popup that tells you to open Pullwell once when no starter is registered yet. **Load the new
  extension zip once** (Options → Browser); the old one keeps working as before but cannot start Pullwell.
- Tested in a real Chromium on Linux and on a Windows runner: closed program, click, started, file taken over; no
  starter, the browser downloads as usual; "Try again" in the popup starts it.

## 0.13.1 (2026-11-14)

Releases only. There are no more test builds.

- The "Which versions" choice (Releases / Test builds) is gone from Options, Updates, and a copy that had picked test
  builds goes back to releases by itself. Updates now come only from the newest tested release.
- The workflow that published a test build for every change is removed.
- Final look refinements from the visual review: wider progress column when the table fits to the window, a
  stronger finish pulse, a soft glow on hovered New download, and an ambient glow behind the percentage in the dark
  progress window.

## 0.13.0 (2026-11-14)

Pullwell Flow: a calmer graphite look with livelier, cheaper progress. Interface only; the download engine is unchanged.

- **New palette.** Neutral graphite dark theme and a cooler, separate light theme. Teal means downloading, green done,
  violet queued, amber retry/waiting, red failed.
- **Progress you can read.** Longer, thicker bars with a soft glow on live downloads only; paused, queued and finished
  rows stay still. Bars glide to each new real value (never guessed ahead), and a finished download gets a short green
  pulse. The download window's bar and part map are larger.
- **File names first.** Column widths rebalanced so names are no longer cut short.
- **Cheaper.** Rows are updated in place instead of rebuilt, and bars move by transform, so ten live downloads use
  about 6% of one core in a software-rendered test browser; animations stop while the window is hidden and under
  reduced-motion.

## 0.12.0 (2026-11-13)

Problem reports: the log can now reach the developer, so errors on other computers get found and fixed.

- **On by default, and told first.** The first time the window opens after this update, a notice says what is sent
  and where; nothing is sent before it has been shown. `Options → Advanced → Send problem reports` turns it off at
  any time (an unsent crash report is then never sent).
- About every 6 hours (and a few minutes after a start that follows a crash) the new lines of the log go out, with a
  random install number (not linked to you), the Pullwell and Windows versions, the processor count, the language and a
  few on/off settings. Repeated lines are folded and the per-minute counts added up. Links, sites, file names, folders
  and your user and computer names are never in it (the log scrubber, see 0.11.0).
- Reports go to a Firebase database whose rules only allow adding a report of this shape; nothing can be read back
  with the key in the program. Only the developer reads them.
- The README, the About box, the privacy policy and the store text no longer say "no telemetry"; they say what is sent.
- Report a problem no longer claims the log lists the sites you downloaded from (it has not since 0.11.0).

## 0.11.0 (2026-11-13)

A better log, so a problem can be understood afterwards from `Tools → Open log`. Nothing is sent anywhere.

- Every download now has its story in the log: started (resume point, mirrors, retry number), finished, paused, and
  every problem with a short cause (`http-403`, `timeout`, `dns`, `disk-full`, `reset` ...). Links, sites and file
  names never appear, only the download's number.
- Settings changes are logged by name (and value for switches and numbers).
- The log says how the last run ended (normally, or not by itself: a freeze, a crash, Windows shutting down), keeps
  the crash report of a run that crashed (`data/crash.1.txt`, and its first lines in the log), and starts every run
  with a session line (version, Windows build, processor count).
- Sleep and freezes ("the program did not run for N s"), network changes, and memory (once an hour) are logged.
- Frequent events are counted and written once a minute instead of line by line.
- Errors in the window's own script are logged (message and place only); the one place that used to swallow
  crashes in the torrent code now logs them too.
- A scrubber on every line removes links, e-mail addresses, the Windows user name, the computer name and the home
  folder, whatever wrote the line. The activity feed's file names no longer reach the log.

## 0.10.2 (2026-11-13)

- The name Pullwell is final: the README no longer calls it a working name.

## 0.10.1 (2026-11-13)

- Help → About now links to the developer's site, [nisarworks.com](https://nisarworks.com/), where the other free
  tools are listed (with an Urdu translation of the line).

## 0.10.0 (2026-11-12)

- **A refreshed workspace.** Warm light and dark themes, clearer navigation and file icons, a live transfer summary,
  useful empty states, tidier settings and dialogs, and responsive layouts that keep controls practical in smaller
  windows. Comfortable and compact rows remain available, with restrained animations that respect reduced motion.
- **A separate progress window for each download.** Click the arrow in a download's progress view, or choose
  **Open in separate window** from its right-click or Downloads menu. Each window shows live progress, speed,
  connections and recent events, with its own Pause, Resume, Open and Properties controls. Reopening the same
  download restores its existing window. Closing a progress window or the main view leaves downloads running.
- **Clearer recovery and keyboard behavior.** Progress windows recover after a lost connection and clear their
  details and related dialogs if the download is removed. Dialogs contain and restore keyboard focus, settings tabs
  support arrow keys, progress indicators expose their values, and controls have accessible names.
- **A matching browser popup.** Clear loading, connected, pairing and unavailable states, with the same visual
  language as the application. Existing browser download handoff and permissions are unchanged.
- English and Urdu cover the new interface, including larger text and right-to-left layouts. File names, URLs and
  queue names stay literal. The download engine, server and API behavior are unchanged.

## 0.9.3 (2026-11-12)

- Fixed: a download that the browser kept starting again (a page that retries after the browser's download was taken
  over) brought the "Download file info" box back every time you pressed Cancel. A link you cancel in that box is now
  not offered again for three minutes when the browser starts it by itself. A link you choose by hand (right-click
  menu, the button on a video) is never held back. Needs the extension from 0.9.3 (it tells the program which
  downloads the browser started by itself).

## 0.9.2 (2026-11-12)

- Test-only: the Windows check "a link on the command line reaches the running copy" no longer fails at random; it
  waits for the hand-over and accepts the window taking the link first. The log now says when the window took it.

## 0.9.1 (2026-11-12)

- **Languages: English and اردو only.** The first release carried five more languages (Español, Français, Deutsch,
  Português, العربية). They are removed: every language has to be proofread and tested on every change, and that is
  more than one person can keep up with. Choosing one of them now falls back to English. The translation system
  is unchanged, so another language can be added later by adding one file.

## 0.9.0 (2026-11-12)

- **Languages.** Español, Français, Deutsch, Português (Brasil), العربية and اردو (right-to-left, mirrored layout) for the
  whole window: menus, dialogs, Options, messages and errors. Choose it in View → Language or Options → General;
  "Automatic" follows the browser's language. Text that has no translation stays in English, never blank. The
  tray menu and the Windows notifications follow the window's language too, and the browser extension (its popup and
  the button on videos) follows the browser's language. The translations were written by Claude and have not been
  reviewed by native speakers yet: wording corrections are welcome.
- The toolbar drops its labels earlier in the translated languages so everything still fits.
- Dates and times in the list follow the chosen language.
- Checks: every language is tested on GitHub's Windows runners (translated menus and buttons, no English left in any Options
  tab, right-to-left for Arabic and Urdu, the choice kept after a restart), and a missing or mismatched translation fails
  the build.

## 0.8.0 (2026-11-12)

- **Saved logins per website.** Options → Connection → Manage logins: type a website, a user name and a password once.
  Every download from that website and its subdomains then uses it, also the "Download file info" check, and it is
  never sent to another website (not even to a mirror). The password is kept in `data/logins.json` sealed with your
  Windows account (it is useless on another PC or for another Windows user) and is never shown again.
- **Speed limit for one download, any number.** Properties and Add with options have a "Speed limit, KB/s" field (the
  right-click menu still has its presets).
- **Metalink.** A `.meta4` or `.metalink` link (typed, pasted, or right-click → Download with Pullwell) adds every file
  it lists: the best address first, the others as mirrors, with its checksum (SHA-256, SHA-1 or MD5) and its name.
  Both Metalink versions 3 and 4 are read.
- A link that is already in the list as a mirror of another download now counts as a duplicate.

## 0.7.5 (2026-11-11)

- **Only one highlighted row in menus.** In the menu bar and the right-click menu, a row could stay highlighted
  (the first one, or the one that opened a submenu) while the row under the mouse was highlighted too, so two or three
  rows were green at once, mostly in menus with a submenu. The highlight now follows the mouse and the keyboard
  together, so there is one green row; a menu title or submenu parent that is open is only tinted grey.

## 0.7.4 (2026-11-11)

- **One word for pausing a download.** The toolbar and right-click menu said "Stop", the list said "Paused", the
  progress window said "Pause" and the bulk buttons said "Stop all" / "Start all". It is now Pause, Paused and Resume
  everywhere: Pause, Pause all, Resume, Resume all (also in the keyboard help, the warning for sites that cannot
  resume, the queue dialog and the quit question).

## 0.7.3 (2026-11-11)

- **Update check no longer fails with "GitHub answered HTTP 403".** GitHub limits anonymous requests to its programming
  interface now and then, so the check failed at random times while the window still said "You have the newest
  version". The check now falls back to GitHub's ordinary release page, which has no such limit, and when it cannot
  check at all the window says "Could not check for updates" instead of claiming you are up to date.

## 0.7.2 (2026-11-11)

- **Sites that only let a real browser in (Cloudflare and similar).** testfile.org answers Pullwell with HTTP 403 from
  Cloudflare however the request is made, while the browser is let in; Pullwell cannot get past that. Before, a
  right-click "Download with Pullwell" on such a link did nothing. Now the browser downloads it itself (the extension's
  badge shows B), and so does the video button. A download the browser starts by itself on such a site stays with the
  browser, as in 0.7.1.

## 0.7.1 (2026-11-11)

- **Sites that refuse Pullwell (for example testfile.org).** When a site answers "refused" (HTTP 401/403), Pullwell
  now asks again the way a browser does (with the site's own address as the page it came from, then browser-style
  headers, then without a range request) before giving up. The message now shows the HTTP status and server, so the
  cause is visible. For a browser download, if the site still refuses Pullwell, the browser keeps its own download
  instead of the download being lost.
- **No download button on YouTube.** YouTube plays video in small separate pieces, so the button could only say "No
  video link found" there. It no longer appears on YouTube.

## 0.7.0 (2026-11-11)

- **Ask before a browser download starts.** A download the browser extension takes over now opens the "Download file
  info" box first (name, folder, size, Start download / Download later / Cancel), like IDM, so a wrong click does not
  start a download. Options -> Browser -> "Ask before a browser download starts" turns it off. The box keeps the
  browser's sign-in details, so links that need them still work.
- **A download button on videos** in the browser (extension): a small "Download with Pullwell" button appears over a
  video when the mouse is on it. It works for direct video links and for streams the page loads (HLS). It needs the
  extension's "Allow for all sites" and can be switched off in the extension's popup. Reload the page after
  installing or changing it.
- **Steady window sizes.** The Options window is the same size on every tab (it used to grow and shrink with each
  tab's content), and all dialogs now use one of four widths, so the window does not change size as you move between
  related dialogs (Add, Checking the link, Download file info).
- Browser extension: a download of unknown size whose link has no file ending is taken over by its content type
  (included since 0.6.2).

## 0.6.2 (2026-11-11)

- Fixed: the browser extension did not take over a download when the site did not announce its size and the link had
  no file ending (for example a "Save link as" on testfile.org/files-5GB), so the browser saved the file itself. Such
  a download is now taken when the site says it is an archive, a program, a disc image or a video.

## 0.6.1 (2026-11-11)

- Fixed: the speed limit list said "250 KB/s" for a limit that is really 256 KB/s (limits count in binary units, as
  the sizes do); it now says 256 KB/s everywhere.
- Fixed: Uninstall with "also delete data" could leave the data folder behind when the window's helper processes were
  slow to let go of it; it now tries six times instead of three.
- Tests only: steadier Windows checks (Space to resume, uninstall).

## 0.6.0 (2026-11-11)

- **New look, "Precision flow".** A redesigned window: calmer light and dark themes, Segoe UI Variable text with
  Bahnschrift numbers, a flow line showing how each download is split into parts, a clearer progress window with a
  speed graph, and tidier menus and dialogs. View -> Row spacing switches between comfortable and compact rows.
- **Separate copy**: a copy of Pullwell with a `separate-copy` file next to it keeps its own data and never touches
  the Start menu entry, the `pullwell://` link or Start with Windows, so it can be tried next to the installed one.
- Tests: the real window, the tray icon, finished-download notifications and the browser extension are now checked on
  a Windows machine at GitHub, including 150 % and 200 % screen scales.
- Fixed: Uninstall could leave the data folder behind when the program was still closing.
- Fixed: a timing check of the download engine that failed at random on Windows (tests only).

## 0.5.0 (2026-11-10)

- **Downloads that cannot resume are marked.** Some websites do not allow continuing a download; stopping one throws
  away what is downloaded. Stop (and Stop all) now asks first for such a download, and its progress window says
  "Can resume: No".
- **View → Text size** (Small, Normal, Large, Larger), for big or high-resolution screens; menus and dialogs fit.
- A **Website** column (View → Columns), off at first.
- Fixed (found by the new Windows check): **Start with Windows** failed on a Windows user profile that had no
  startup list yet; it is now made when missing.
- Fixed: Uninstall right after Pullwell started could leave the Start menu entry behind.
- **Open when finished**: a tick in the "Download file info" dialog (remembered for the next download), or
  right-click → Open when finished. A program or installer is never started by itself: it is shown in its folder
  instead. A file with a checksum is only opened when the checksum matched.
- **Move to another folder** (right-click, or the Downloads menu): moves a finished file, also to another drive.
- **Check the checksum** of a finished file afterwards: paste the checksum from the website.
- Unfinished files are now called `name.pullwell-part` (and `.pullwell-state`) instead of `.nmpart` and `.nmdl`;
  downloads that were running during the update are taken over and continue.
- Tests now also run on a Windows machine at GitHub, which starts the real program and checks Start with Windows, the
  Start menu entry, the link registration, the self-update and Go back, keeping the PC awake, a protected folder and
  Uninstall.
- Pullwell is a standalone program: it needs nothing from NetMerge and no longer follows NetMerge's copy of the
  download engine. The engine notes about keeping the two in step are removed. A download list saved by NetMerge can
  still be loaded (Tasks → Load a list), so existing downloads can be moved over.
- Anonymous FTP logins give "pullwell@" instead of "netmerge@" as the password.

## 0.4.1 (2026-11-10)

- The "Download this?" offer for a copied link is a real Windows notification with a **Download…** button. The
  classic notification used before could not be clicked on Windows 11.
- README: the features added in 0.3 and 0.4.

## 0.4.0 (2026-11-10)

- **Real Windows notifications.** "Download finished" now has **Open** and **Open folder** buttons, and a click on
  a notification brings up Pullwell (several finished downloads: the Finished list). They also stay in the
  notification centre. The buttons work through `pullwell://` links that only Pullwell itself can make valid (each
  carries a one-time code), and a program file is never opened from a notification. Without the Start menu entry
  Windows does not allow such notifications, and the classic ones are used.
- The empty list offers **Connect a browser**.
- A second copy of a file keeps double endings together: `go.src (2).tar.gz` instead of `go.src.tar (2).gz`.
- **Show a finished download** (Options → General, off by default): when a download finishes, the window comes up
  with that download, Complete, and Open and Open folder buttons, also when the window was closed.
- Help → **What's new** (the release notes) and **Report a problem** (GitHub, with the version filled in).
- A full disk says how much space the file needs and how much is free.
- When the program's folder is protected (Program Files, for example), the data goes to your own app data folder,
  and Updates explains why it cannot replace itself there.
- A failed automatic update waits an hour before it is tried again (it was tried every 15 seconds).
- While a download waits to try again (the site did not answer), the list keeps showing how much was already
  downloaded instead of 0%; it continues from there.

## 0.3.0 (2026-11-10)

- **The PC stays awake while downloading** (Options → Schedule, on by default): Windows' sleep timer no longer
  stops a long download. The screen can still turn off, and the PC may sleep again when nothing downloads.
- **Proxy.** Options → Connection → Proxy: "Same as Windows" (the default; what Settings → Network → Proxy says,
  including the list of addresses that go direct), "No proxy", or "This proxy" (host:port, or socks5://host:port,
  with user:password@ if the proxy asks for it). Downloads and the update check use it; **Test** checks it works.
  An automatic proxy setup script is not read; Options says so, and you can type the proxy instead.
- **Rename** a download (F2, or right-click → Rename): a finished file is renamed in its folder; one that has not
  started yet is saved under the new name.
- **Speed limit at a click**: click the speed in the status bar, or Tools → Speed limit for all downloads.
- The tray menu has **Add a download** (with the copied link already in it, when there is one) and **Open the
  download folder**.
- `Pullwell.exe <link>` opens the Add dialog with that link (also when Pullwell is already running).
- **Save the list** now writes the file into your download folder and shows it; in the program's own window the
  old way saved nothing.
- Loading a list whose downloads are all already there says so, instead of showing an error.
- Fixed: a numbered series typed in the Add dialog (`file[001-050].jpg`) was checked as one literal link and
  failed; it is now added as a series.
- Confirmations (shut down when finished, delete a queue, run a program after each download) are Pullwell dialogs
  instead of browser boxes.

## 0.2.0 (2026-11-10)

The first public version. Download `Pullwell.exe`, put it in a folder of its own and start it; from then on it
updates itself. See the README for connecting your browser.

- **A file name you type is kept.** A name you type in the "Download file info" dialog was replaced by the website's
  own name whenever the website suggested one. This is fixed (it was inherited from NetMerge's engine and is reported
  there).
- **Connect a browser** saves the extension straight into your download folder and opens it, instead of relying on
  the window to download the file.
- Notifications show Pullwell's own icon.
- **Looks installed.** The program has its own icon (in Explorer, the taskbar, Alt+Tab and the title bar) and version
  details (Explorer → Properties → Details, Task Manager). Pullwell adds itself to your Start menu, so Windows search
  finds it and notifications show "Pullwell" with its icon; the entry follows the program if you move its folder,
  and can be switched off in Options → General. **Options → Advanced → Uninstall** removes the Start menu entry, the
  startup entry and the program file, and on request the download list, settings and log; downloaded files are
  never touched. No administrator rights are needed for any of it. The icon and version details are generated by
  `go run ./scripts/mkres` (plain Go, no extra tools).
- **Progress window** for a download: double-click (or Enter) on an unfinished download, or "Progress" in the
  right-click and Downloads menus. It shows the percentage, size, what is downloaded, speed, time left, the number of
  connections, the parts of the file and the latest events, and refreshes while it is open. Pause and Resume work
  from it; when the download finishes it says Complete and offers Open and Open folder.
- **Offer links I copy** (Options → General, off by default): copying a link to a file (program, archive, video,
  PDF and so on) or a magnet link anywhere in Windows brings a notification "Download this with Pullwell?";
  clicking it opens the Add dialog with the link. Nothing is downloaded without confirming, each link is offered
  once, and links copied inside Pullwell's own window are not offered. Windows tells Pullwell about clipboard
  changes; it does not keep reading the clipboard.
- **Go back** now sticks: the version you went back from is not installed by itself again (you can still install it
  by hand), and the restart says "went back" instead of "updated".
- Two more failures explained in plain words: a file name or folder path too long for Windows, and a download
  folder that is not there any more (a removed drive).
- **Menu bar** at the top of the window: Tasks (add a link, add with options, torrent file, grab links from a page,
  load or save the list, quit), Downloads (open, open folder, resume, stop, download again, start/stop all, queue,
  speed limit, copy link, properties, select all, delete), View (categories panel, toolbar labels, status bar,
  columns, sort, show, theme, refresh), Tools (scheduler and queues, folders, options, connect a browser, open the
  download or log folder) and Help (keyboard shortcuts, check for updates, about). It works as in other Windows
  programs: Alt or F10 goes to it, Alt+T/D/V/O/H opens a menu, arrows move (also into submenus), Enter chooses,
  Escape closes; with the mouse, moving across the titles switches menus. Entries that do not fit the selection are
  greyed out. Columns can now be hidden, and **Download again** fetches a finished or failed file once more (the old
  file is kept).
- **Updates itself.** Install once; new versions are installed by Pullwell, which then restarts. Options → Updates
  shows the version, checks, installs, and can go back to the previous version. By default an update is installed
  by itself when nothing is downloading (unfinished downloads continue afterwards); it can be switched to "ask
  first". Updates come from GitHub releases (or test builds) once the project is public, and, while testing, from a
  `Pullwell-update.exe` placed next to the program. Every update is checked against its SHA-256 fingerprint. No
  script or PowerShell is used: Pullwell renames its own file to `Pullwell-previous.exe`, puts the new one in its
  place, starts it and closes; the new copy waits until the old one has ended.
- **Start with Windows** (Options → General): one entry in the current user's startup list, no administrator rights,
  no scheduled task. Pullwell then starts in the notification area. A copy started with its own data folder
  (`-root`) refuses, so a test copy cannot replace the real one.
- Notifications are grouped: downloads that finish within a few seconds of each other give one notification
  ("4 downloads finished") instead of one each, and problems are shown separately.
- **Browser extension** for Chrome, Edge, Brave and Firefox (from NetMerge, renamed): big downloads and "Download
  with Pullwell" from the right-click menu go to Pullwell; if Pullwell is not running the browser downloads as
  usual. The program carries the extension and offers it in **Options → Browser → Connect a browser**, with the
  pairing code, so the extension always matches the program. The extension finds Pullwell on its fixed ports
  (9197, then 9297, 9397, 9497) and checks it is really Pullwell before pairing. Connected browsers are listed
  there and can be disconnected; the size limit and an off switch are in the same tab.
- **Its own window.** The program now opens in a normal Windows window with Microsoft's WebView2 inside (built into
  Windows 10 and 11), instead of an Edge or Chrome "app" window. It needs no extra DLL and no third-party code. If
  WebView2 is missing or fails, it falls back to Edge or Chrome by itself, and the log says why. The window remembers
  its size, place and whether it was maximised, follows the screen's scaling, has a dark title bar when Windows is
  dark, and its own taskbar entry. Closing it keeps the program in the notification area (a one-time notice says
  so). Links that open a new window go to the default browser, web links only. `-ui app` or `-ui browser` forces
  the old ways, `-debug` allows the developer tools.
- **A compact main window in the style of IDM** instead of one long page: a toolbar (Add URL, Resume, Stop, Stop all,
  Start all, Delete, Delete completed, Scheduler, Grabber, Options), categories and queues on the left, a table of
  downloads (name, size, status with a progress bar, speed, time left, date added, description) and a status bar
  with the total speed. Columns can be sorted and resized. Select with click, Ctrl+click, Shift+click or the arrow
  keys; right-click for Open, Open folder, Resume, Stop, move in the queue, queue, speed limit, copy link,
  properties and delete. Keys: Ctrl+N or Insert (add), Ctrl+V with a link copied (add it), Enter (open),
  Alt+Enter (properties), Space (stop or resume), Delete, Shift+Delete (with the file), Ctrl+A, Ctrl+F.
  Links and .torrent files can be dropped onto the window. Options are in one dialog with tabs. Light and dark
  follow Windows, or can be chosen.
- **The first program you can run (Windows).** It starts, shows the downloads page in its own window (Edge or
  Chrome in app mode for now; the built-in WebView2 window comes later), sits in the notification area, and
  downloads. Closing the window keeps it running; the tray icon opens it again, shows what is downloading, and has
  Pause all, Resume all and Quit. Starting it a second time brings the open window to the front instead of
  starting a second copy. Finished downloads show a notification next to the tray icon. Data is kept in a `data`
  folder next to the program.
- The local page and API listen on 127.0.0.1 only, port 9197 (9297, 9397 or 9497 if it is taken). They refuse
  requests addressed to any other name, changes without the program's own header, and calls from other web pages.
- The engine's messages name the program instead of NetMerge, and the page drops NetMerge's per-connection settings
  (one connection here; NetMerge, if it runs, merges lines underneath). The browser extension comes later.
- Repository started: licence, README, design of the window, tray and notifications, and the product name kept in
  one place (`appname.go`) so a rename is cheap.
- The download engine (`dm/`) copied from NetMerge 3.11.20 (commit `0bfab33`), including the 3.11.20 fix:
  when a server refuses a download and no referer was given, it asks once more with the site's own address as the
  referer.
- The parts of the window, tray and notification design that need no Windows, each with tests:
  - `pullwell://` links from toast buttons. Only five actions exist; everything except "show" needs a one-time
    random token that Pullwell itself put in the toast, so a web page cannot use the link to open your files; and a
    program file (`.exe`, `.msi`, scripts and similar) is never opened from a link.
  - Notification grouping: downloads that finish together give one notification ("5 downloads finished"), and
    problems are shown separately. New setting levels: all, problems only, off.
  - The saved window position is checked against the monitors that exist, so the window never opens off screen.
