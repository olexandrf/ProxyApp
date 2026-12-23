"""Parse a Google results page with selectolax.

Google's class names are obfuscated and change, so the parser anchors on structure and
attributes (h3 inside a link, data-hveid containers, data-q, /search? links) with
fallback chains.
"""

import re
from urllib.parse import parse_qs, urljoin, urlparse

from selectolax.lexbor import LexborHTMLParser as HTMLParser
from selectolax.lexbor import LexborNode as Node

GOOGLE = "https://www.google.com"

EMPTY_MARKERS = ("did not match any documents", "no results found for")

# A bare host in a cite, as in "wikihome.example.com › compare".
_HOST = re.compile(r"^[a-z0-9-]+(\.[a-z0-9-]+)+(\s|$)", re.I)


def _text(node: Node | None) -> str:
    return " ".join(node.text(separator=" ").split()) if node else ""


def _ancestor(node: Node, pred) -> Node | None:
    cur = node.parent
    while cur is not None:
        if pred(cur):
            return cur
        cur = cur.parent
    return None


def _inside(node: Node, *ids: str) -> bool:
    return _ancestor(node, lambda n: n.attributes.get("id") in ids) is not None


def resolve_link(href: str) -> tuple[str, str]:
    """Return (link, link_source). /goto?url= and /url?q= carry the target in the query.

    Google may put an encoded token there instead of the address. Such a link still leads to the
    site, but only through Google, so it is kept as a full Google address ("goto_encoded").
    """
    if href.startswith(("http://", "https://")):
        return href, "direct"
    u = urlparse(href)
    if u.path in ("/goto", "/url"):
        qs = parse_qs(u.query)
        target = (qs.get("url") or qs.get("q") or [""])[0]
        if target.startswith(("http://", "https://")):
            return target, "goto_decoded"
        if target and not target.startswith("/"):
            return urljoin(GOOGLE, href), "goto_encoded"
    return href, "unresolved"


def _result_block(h3: Node) -> Node:
    """The largest ancestor that holds this title and no other: the whole result."""
    cur = h3
    while cur.parent is not None and cur.parent.tag != "body" and len(cur.parent.css("h3")) == 1:
        cur = cur.parent
    return cur


def _looks_like_address(text: str) -> bool:
    """A cite that shows where the result leads. Videos and forums put view or comment counts there."""
    return text.startswith(("http://", "https://")) or "›" in text or bool(_HOST.match(text))


def _host(link: str) -> str:
    host = urlparse(link).hostname or ""
    return host.removeprefix("www.")


def _host_of_address(text: str) -> str:
    """runrepeat.com from "https://runrepeat.com › guides › best-running-shoes"."""
    first = text.split("›")[0].strip()
    return _host(first if "://" in first else f"https://{first}")


def _displayed(link: str) -> str:
    """Google's way of showing an address: "www.youtube.com › watch"."""
    u = urlparse(link)
    first = next((part for part in u.path.split("/") if part), "")
    return f"{u.hostname} › {first}" if first else (u.hostname or "")


def parse_organic(tree: HTMLParser) -> list[dict]:
    results, seen = [], set()
    root = tree.css_first("#rso") or tree.css_first("#search") or tree.body
    if root is None:
        return results
    for h3 in root.css("h3"):
        if _inside(h3, "tads", "tadsb"):
            continue
        a = _ancestor(h3, lambda n: n.tag == "a" and "href" in n.attributes)
        if a is None:
            continue
        link, source = resolve_link(a.attributes.get("href") or "")
        if source == "unresolved" or link in seen:
            continue
        seen.add(link)
        result = _result_block(h3)
        if source == "goto_encoded":
            # Videos keep the target in data-curl; ordinary web results have no full address
            # anywhere on the page, only the Google link and the breadcrumb in <cite>.
            curl = result.css_first("[data-curl]")
            target = curl.attributes.get("data-curl") or "" if curl is not None else ""
            if target.startswith(("http://", "https://")):
                link, source = target, "data_curl"
        block = _ancestor(h3, lambda n: "data-hveid" in n.attributes) or a.parent
        snippet_node = None
        if block is not None:
            snippet_node = (
                block.css_first("[data-sncf]")
                or block.css_first('div[style*="line-clamp"]')
                or block.css_first(".VwiC3b")
            )
        cites = [_text(c) for c in result.css("cite")] or [_text(a.css_first("cite"))]
        address = next((c for c in cites if _looks_like_address(c)), "")
        if source == "goto_encoded":
            displayed, domain = address, _host_of_address(address) if address else ""
        else:
            displayed, domain = address or _displayed(link), _host(link)
        results.append(
            {
                "position": len(results) + 1,
                "title": _text(h3),
                "link": link,
                "displayed_link": displayed,
                "domain": domain,
                "source": _text(result.css_first(".VuuXrf")),
                "link_source": source,
                "snippet": _text(snippet_node),
            }
        )
    return results


def parse_ads(tree: HTMLParser) -> list[dict]:
    ads = []
    for block in tree.css("#tads [data-text-ad], #tadsb [data-text-ad]"):
        a = block.css_first("a[href]")
        heading = block.css_first('[role="heading"]') or block.css_first("h3")
        if a is None or heading is None:
            continue
        display = block.css_first(".x2VHCd") or block.css_first("cite")
        desc = block.css_first(".p4wth") or block.css_first(".MUxGbd") or block.css_first("[data-content-feature]")
        # The ad's own address is in data-pcu; the href is Google's click-tracking link.
        pcu = next((n.attributes.get("data-pcu") or "" for n in block.css("[data-pcu]")), "")
        link = pcu if pcu.startswith(("http://", "https://")) else resolve_link(a.attributes.get("href") or "")[0]
        ads.append(
            {
                "position": len(ads) + 1,
                "title": _text(heading),
                "link": urljoin(GOOGLE, link),
                "displayed_link": _text(display),
                "description": _text(desc),
            }
        )
    return ads


def parse_related_questions(tree: HTMLParser) -> list[dict]:
    """People also ask. The block around the questions carries the user's own query in
    data-initq, and each question repeats data-q on inner nodes, so only the pairs count."""
    out, seen = [], set()
    nodes = tree.css(".related-question-pair[data-q]") or tree.css("[data-initq] [data-q]")
    for node in nodes:
        q = " ".join((node.attributes.get("data-q") or "").split())
        if q and q not in seen:
            seen.add(q)
            out.append({"question": q})
    return out


def parse_related_searches(tree: HTMLParser) -> list[dict]:
    out, seen = [], set()
    for a in tree.css("#botstuff a[href], #bres a[href]"):
        href = a.attributes.get("href") or ""
        if not href.startswith("/search?"):
            continue
        qs = parse_qs(urlparse(href).query)
        if "start" in qs:
            continue  # the page numbers and "Next" at the bottom
        q = (qs.get("q") or [""])[0] or _text(a)
        if q and q not in seen:
            seen.add(q)
            out.append({"query": q, "link": urljoin(GOOGLE, href)})
    return out


def parse_serp(body: str) -> dict:
    tree = HTMLParser(body)
    return {
        "organic_results": parse_organic(tree),
        "ads": parse_ads(tree),
        "related_questions": parse_related_questions(tree),
        "related_searches": parse_related_searches(tree),
    }


def is_empty_serp(body: str) -> bool:
    low = body.lower()
    return any(m in low for m in EMPTY_MARKERS)
