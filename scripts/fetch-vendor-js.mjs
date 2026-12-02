#!/usr/bin/env node
//
// Mirrors the esm.sh module graphs of ENTRIES into local files, rewriting every
// import to a relative path so the browser never hits esm.sh at runtime.
//
// Reproducibility: esm.sh serves range specifiers (e.g. /d3@^7.9.0) from a
// short-lived cache that rolls forward when upstream publishes, which used to
// change the fetched bytes (and the Nix outputHash) every few days. To pin the
// graph, every esm.sh URL is fetched with ?pin=<ESM_BUILD>, which resolves all
// ranges inside one fixed esm.sh build and redirects to exact-version URLs
// served with `cache-control: immutable`. The output is therefore stable; bump
// ESM_BUILD deliberately to upgrade, then refresh the outputHash in flake.nix.

import { mkdir, writeFile, access } from "node:fs/promises";
import { dirname, join, posix } from "node:path";

const ESM_ORIGIN = "https://esm.sh";

// esm.sh build version that all module resolutions are pinned to.
const ESM_BUILD = "v135";

const ENTRIES = [
	{ name: "material-web", url: "https://esm.sh/@material/web@2.5.0/all.js" },
	{ name: "mermaid", url: "https://esm.sh/mermaid@11.17.2" },
];

const IMPORT_RE = /(?<![\w@"'])import\s*["']([^"']+)["']|(?<![\w@"'])(?:import|export)\b[^;"'()]*?\bfrom\s*["']([^"']+)["']|(?<![\w@"'])import\(\s*["']([^"']+)["']\s*\)/g;

function pinUrl(url) {
	const u = new URL(url);
	// /node/* paths are esm.sh's builtin shims (not range-resolved, and they
	// reject the pin param), so leave them unpinned.
	if (u.origin === ESM_ORIGIN && !u.pathname.startsWith("/node/") && !u.searchParams.has("pin")) {
		u.searchParams.set("pin", ESM_BUILD);
	}
	return u.toString();
}

function sanitizeSegment(segment) {
	return segment.replace(/[^a-zA-Z0-9._-]/g, (c) => "_" + c.charCodeAt(0).toString(16) + "_");
}

function localPathFor(url) {
	const u = new URL(url);
	const segments = u.pathname.split("/").filter(Boolean).map(sanitizeSegment);
	let filename = segments.pop() ?? "index";
	if (u.search) {
		filename += sanitizeSegment(u.search);
	}
	if (!/\.(m?js|css)$/.test(filename)) {
		filename += ".mjs";
	}
	segments.push(filename);
	return segments.join("/");
}

async function fetchText(url) {
	const res = await fetch(url);
	if (!res.ok) {
		throw new Error(`fetch failed ${res.status} ${res.statusText}: ${url}`);
	}
	return { canonicalUrl: res.url, body: await res.text() };
}

async function crawl(entryUrl) {
	const visited = new Map(); // canonicalUrl -> { localPath, body, specifiers: [{ raw, requested }] }
	const requestToCanonical = new Map(); // pinned request URL -> final (immutable) URL
	const queue = [pinUrl(entryUrl)];

	while (queue.length > 0) {
		const requested = queue.shift();
		if (requestToCanonical.has(requested)) continue;

		const { canonicalUrl, body } = await fetchText(requested);
		requestToCanonical.set(requested, canonicalUrl);
		if (visited.has(canonicalUrl)) continue;

		const specifiers = [];
		for (const match of body.matchAll(IMPORT_RE)) {
			const raw = match[1] ?? match[2] ?? match[3];
			if (!raw) continue;
			const resolvedUrl = new URL(raw, canonicalUrl).toString();
			if (!resolvedUrl.startsWith(ESM_ORIGIN + "/")) {
				throw new Error(`refusing to follow import outside ${ESM_ORIGIN}: ${resolvedUrl} (from ${canonicalUrl})`);
			}
			const pinned = pinUrl(resolvedUrl);
			specifiers.push({ raw, requested: pinned });
			if (!requestToCanonical.has(pinned)) {
				queue.push(pinned);
			}
		}

		visited.set(canonicalUrl, { localPath: localPathFor(canonicalUrl), body, specifiers });
	}

	return { visited, requestToCanonical };
}

function rewrite(body, fromLocalPath, specifiers, visited, requestToCanonical) {
	let out = body;
	for (const { raw, requested } of specifiers) {
		const target = visited.get(requestToCanonical.get(requested));
		let rel = posix.relative(posix.dirname(fromLocalPath), target.localPath);
		if (!rel.startsWith(".")) rel = "./" + rel;
		out = out.split(`"${raw}"`).join(`"${rel}"`).split(`'${raw}'`).join(`'${rel}'`);
	}
	out = out.replace(/\/\/# sourceMappingURL=.*$/gm, "");
	out = out.replace(/\/\*# sourceMappingURL=.*?\*\//g, "");
	return out;
}

async function main() {
	const outDir = process.argv[2];
	if (!outDir) {
		console.error("usage: fetch-vendor-js.mjs <output-dir>");
		process.exit(1);
	}

	for (const entry of ENTRIES) {
		const entryMarker = join(outDir, entry.name, "entry.mjs");
		if (await access(entryMarker).then(() => true).catch(() => false)) {
			console.log(`${entry.name} already present at ${entryMarker}, skipping (delete the directory to refetch)`);
			continue;
		}

		console.log(`Crawling ${entry.name} from ${entry.url} (pin=${ESM_BUILD}) ...`);
		const { visited, requestToCanonical } = await crawl(entry.url);

		const entryInfo = visited.get(requestToCanonical.get(pinUrl(entry.url)));
		entryInfo.localPath = "entry.mjs";

		let fileCount = 0;
		for (const [, info] of visited) {
			const rewritten = rewrite(info.body, info.localPath, info.specifiers, visited, requestToCanonical);
			const fullPath = join(outDir, entry.name, info.localPath);
			await mkdir(dirname(fullPath), { recursive: true });
			await writeFile(fullPath, rewritten);
			fileCount++;
		}
		console.log(`  wrote ${fileCount} files under ${entry.name}/`);
	}
}

main().catch((err) => {
	console.error(err.stack || err.message);
	process.exit(1);
});
