// The worker runs first for the pages, the Company mail link, and the promo video, named in
// wrangler.jsonc. For a page it counts the visit and serves the static file unchanged. The mail
// link is counted the same way and then sent on to a prepared mail, so a view of the Company page
// and a press of its mail button are two separate counts. The video needs byte ranges so browsers
// can seek it and iPhones can play it, and static assets ignore Range, so the worker slices it.

// pages are the paths counted, each mapped to the name its count is kept under.
const pages = new Map([
  ["/", "/"],
  ["/index.html", "/"],
  ["/privacy", "/privacy"],
  ["/privacy.html", "/privacy"],
  ["/company", "/company"],
  ["/company.html", "/company"],
]);

// requestPath is the path of the Company mail button. requestTo is the address it writes to.
const requestPath = "/company/request";
const requestTo = "company@whotoask.app";

// requestMail is the prepared mail the button opens, asking the two things a reply needs.
const requestMail = "mailto:" + requestTo +
  "?subject=" + encodeURIComponent("WhoToAsk Company") +
  "&body=" + encodeURIComponent("How many engineers work at your company?\n\n" +
    "Which area would you watch first?\n\n");

// programs matches the user agents of crawlers, link previews, and command line fetchers, so
// visits from people can be told apart from the rest.
const programs = /bot|crawl|spider|slurp|preview|fetch|curl|wget|python|go-http|httpclient|headless|monitor/i;

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname === "/assets/promo.mp4") {
      return video(request, env);
    }
    if (url.pathname === requestPath) {
      if (request.method === "GET" && env.VISITS) {
        count(env.VISITS, request, url, requestPath, 302);
      }
      return Response.redirect(requestMail, 302);
    }
    const response = await env.ASSETS.fetch(request);
    const page = pages.get(url.pathname);
    if (page && request.method === "GET" && env.VISITS) {
      count(env.VISITS, request, url, page, response.status);
    }
    return response;
  },
};

// count keeps one visit: the page, the site that linked to it, the country Cloudflare reports, and
// whether a browser or a program asked. It keeps no address, no full user agent, and no cookie.
function count(visits, request, url, page, status) {
  let from = "";
  try {
    const referrer = new URL(request.headers.get("Referer") || "");
    if (referrer.hostname !== url.hostname) {
      from = referrer.hostname;
    }
  } catch {
    from = "";
  }
  const agent = request.headers.get("User-Agent") || "";
  const kind = agent === "" || programs.test(agent) ? "program" : "browser";
  visits.writeDataPoint({
    blobs: [page, from, request.cf?.country || "", kind],
    doubles: [status],
    indexes: [page],
  });
}

// video answers the promo video with byte ranges.
async function video(request, env) {
  const asset = await env.ASSETS.fetch(request.url);
  if (!asset.ok) {
    return asset;
  }
  const bytes = await asset.arrayBuffer();
  const size = bytes.byteLength;
  const headers = new Headers(asset.headers);
  headers.set("Accept-Ranges", "bytes");
  headers.set("Content-Length", String(size));
  const head = request.method === "HEAD";
  const match = /^bytes=(\d*)-(\d*)$/.exec(request.headers.get("Range") || "");
  const ifRange = request.headers.get("If-Range");
  const stale = ifRange !== null && ifRange !== asset.headers.get("ETag");
  if (!match || (match[1] === "" && match[2] === "") || stale) {
    return new Response(head ? null : bytes, { headers });
  }
  const start = match[1] === "" ? Math.max(size - Number(match[2]), 0) : Number(match[1]);
  const end = match[1] === "" || match[2] === "" ? size - 1 : Math.min(Number(match[2]), size - 1);
  if (start > end) {
    return new Response(null, { status: 416, headers: { "Content-Range": `bytes */${size}` } });
  }
  headers.set("Content-Range", `bytes ${start}-${end}/${size}`);
  headers.set("Content-Length", String(end - start + 1));
  return new Response(head ? null : bytes.slice(start, end + 1), { status: 206, headers });
}
