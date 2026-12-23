from pathlib import Path

import pytest

from serp_worker.classify import classify, classify_exception, failure_code, sorry_ip
from serp_worker.models import Outcome
from serp_worker.parse import is_empty_serp, parse_serp, resolve_link

FIX = Path(__file__).parent / "fixtures"


def read(name: str) -> str:
    return (FIX / name).read_text()


def test_organic_results():
    p = parse_serp(read("serp_normal.html"))
    org = p["organic_results"]
    assert len(org) == 10
    assert [r["position"] for r in org] == list(range(1, 11))
    first = org[0]
    assert first["title"] and first["snippet"] and first["displayed_link"]
    assert first["link"].startswith("https://") and first["link_source"] == "direct"
    # every third result in the fixture uses /goto?url=
    assert org[2]["link_source"] == "goto_decoded" and org[2]["link"].startswith("https://")


def test_extras():
    p = parse_serp(read("serp_normal.html"))
    assert len(p["ads"]) == 2 and p["ads"][0]["title"]
    assert len(p["related_questions"]) == 3
    assert len(p["related_searches"]) == 6
    # ads are not counted as organic
    assert all("Sponsored" not in r["title"] for r in p["organic_results"])


def test_empty_page():
    body = read("serp_empty.html")
    assert parse_serp(body)["organic_results"] == []
    assert is_empty_serp(body)


def test_classify():
    assert classify(200, "https://www.google.com/search?q=x", read("serp_normal.html")) == Outcome.OK
    assert classify(429, "https://www.google.com/sorry/index", read("sorry.html")) == Outcome.CAPTCHA
    assert classify(200, "https://www.google.com/search", read("enablejs.html")) == Outcome.JS_CHALLENGE
    assert classify(200, "https://consent.google.com/ml?continue=x", "") == Outcome.CONSENT
    assert classify(502, "https://www.google.com/search", "no peers") == Outcome.PROXY_ERROR
    assert classify(503, "https://www.google.com/search", "") == Outcome.GOOGLE_5XX


@pytest.mark.parametrize(
    "query",
    [
        "unusual traffic",
        "g-recaptcha",
        'id="captcha-form"',
        "enable javascript",
        "httpservice/retry/enablejs",
        "/sorry/",
    ],
)
def test_words_of_the_query_are_not_a_block(query):
    url = f"https://www.google.com/search?q={query}"
    head = f"<head><title>{query}</title><style>{'x' * 30000}</style></head>"  # real pages have a long head
    results = '<div id="search"><div id="rso"><a href="https://a.example/"><h3>Result</h3></a></div></div>'
    assert classify(200, url, f"<html>{head}<body>{results}</body></html>") == Outcome.OK
    nothing = f'<div id="topstuff">Your search - {query} - did not match any documents.</div>'
    assert classify(200, url, f"<html>{head}<body>{nothing}</body></html>") == Outcome.OK


def test_blocks_are_recognised_without_the_address():
    url = "https://www.google.com/search?q=x"
    assert classify(200, url, '<form id="captcha-form"></form>') == Outcome.CAPTCHA
    assert classify(200, url, "<p>Our systems have detected unusual traffic</p>") == Outcome.CAPTCHA
    assert classify(200, url, '<form action="https://consent.google.com/save"></form>') == Outcome.CONSENT
    assert classify(200, url, "<p>Please enable JavaScript</p>") == Outcome.JS_CHALLENGE


def test_classify_exceptions_and_sorry_ip():
    assert classify_exception(Exception("CONNECT tunnel failed, response 407")) == Outcome.PROXY_AUTH
    assert classify_exception(TimeoutError("Operation timed out after 10000 ms")) == Outcome.TIMEOUT
    assert classify_exception(ConnectionError("Failed to connect")) == Outcome.PROXY_ERROR
    assert sorry_ip("<div>IP address: 100.64.1.9</div>") == "100.64.1.9"


def test_resolve_link():
    assert resolve_link("/url?q=https://a.example/x&sa=U") == ("https://a.example/x", "goto_decoded")
    assert resolve_link("/search?q=x")[1] == "unresolved"
    assert resolve_link("/goto?url=")[1] == "unresolved"
    assert resolve_link("/url?q=/search%3Fq%3Dx")[1] == "unresolved"
    assert resolve_link("/goto?url=CAESabc") == ("https://www.google.com/goto?url=CAESabc", "goto_encoded")


def test_results_with_encoded_links_are_kept():
    org = parse_serp(read("serp_goto_encoded.html"))["organic_results"]
    assert [r["title"] for r in org] == ["Coffee Grinder Guide", "Coffee Grinder Video", "Which grinder do you use?"]
    guide, video, thread = org

    # A web result: only the Google link, but the breadcrumb gives the domain.
    assert guide["link"] == "https://www.google.com/goto?url=CAESexampleTokenOne_-1"
    assert guide["link_source"] == "goto_encoded"
    assert guide["displayed_link"] == "https://grinders.example.com › guide"
    assert guide["domain"] == "grinders.example.com" and guide["source"] == "Grinder Guide" and guide["snippet"]


def test_videos_get_their_address_from_data_curl():
    video = parse_serp(read("serp_goto_encoded.html"))["organic_results"][1]
    assert video["link"] == "https://www.youtube.com/watch?v=abcdefghijk" and video["link_source"] == "data_curl"
    # The cite holds the view count, which is not an address.
    assert video["displayed_link"] == "www.youtube.com › watch"
    assert video["domain"] == "youtube.com" and video["source"] == "YouTube · Grinder Channel"


def test_counts_in_cite_are_not_an_address():
    thread = parse_serp(read("serp_goto_encoded.html"))["organic_results"][2]
    assert thread["link_source"] == "goto_encoded"
    assert thread["displayed_link"] == "" and thread["domain"] == ""
    assert thread["source"] == "Reddit · r/coffee"


def test_extras_on_a_current_page():
    p = parse_serp(read("serp_goto_encoded.html"))
    # The People-also-ask block carries the query itself in data-initq, and answers repeat data-q.
    assert p["related_questions"] == [
        {"question": "Is a burr grinder worth it?"},
        {"question": "How long does a grinder last?"},
    ]
    # Page numbers and "Next" are not related searches.
    assert [r["query"] for r in p["related_searches"]] == ["coffee grinder electric", "coffee grinder manual"]
    assert p["related_searches"][0]["link"].startswith("https://www.google.com/search?q=coffee+grinder+electric")
    (ad,) = p["ads"]
    assert ad["title"] == "Grinders On Sale" and ad["link"] == "https://grinders.example.com/"
    assert ad["description"] == "Free shipping on every burr grinder this week."


def test_failure_code_blames_proxy_only_when_google_never_answered():
    assert failure_code(["proxy_error", "proxy_error", "timeout"]) == "proxy_unavailable"
    assert failure_code(["proxy_error", "captcha", "proxy_error"]) == "upstream_blocked"
    assert failure_code(["captcha", "captcha", "captcha"]) == "upstream_blocked"
    assert failure_code(["google_5xx"]) == "upstream_blocked"
    assert failure_code([]) == "upstream_blocked"
