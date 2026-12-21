-- DuckDB. Run in a fresh session next to arena.parquet. See DEMAND.md for the pinned source.
-- Retain the first turn of each pair. Match a URL within the same model's answer,
-- excluding the automatically appended expandable source list.
CREATE OR REPLACE TEMP VIEW a AS SELECT * FROM read_parquet('arena.parquet',file_row_number=true);
CREATE OR REPLACE TEMP TABLE q AS
SELECT file_row_number id, lower(regexp_replace(trim(messages_a[1].content),'\s+',' ','g')) AS txt
FROM a WHERE languages[1]='English' AND txt<>'';

CREATE OR REPLACE TEMP TABLE evidence AS
WITH base AS (
    SELECT file_row_number id, model_a ma, model_b mb,
        system_a_metadata.web_search_trace[1] sa, system_b_metadata.web_search_trace[1] sb,
        system_a_metadata.formatted_messages[2].content fa, system_b_metadata.formatted_messages[2].content fb
    FROM a
), expanded AS (
    SELECT id, ma m, unnest(sa) s, split_part(fa,'<details',1) answer FROM base
    UNION ALL
    SELECT id, mb m, unnest(sb) s, split_part(fb,'<details',1) answer FROM base
), hits AS (
    SELECT q.txt, split_part(m,'-',1) AS model, s[2] AS url,
        lower(regexp_replace(regexp_extract(url,'^https?://([^/?#]+)',1),'^www\.','')) AS host,
        lower(regexp_extract(url,'^https?://[^/]+(/[^?#]*)',1)) AS pathname,
        coalesce(contains(answer,'href="' || url || '"') OR contains(answer,'](' || url || ')')
            OR contains(answer,'](' || url || '?utm_'),false) AS linked
    FROM expanded JOIN q USING(id)
    WHERE regexp_matches(s[2],'^https?://')
)
SELECT DISTINCT txt,model,host,pathname,linked,
CASE
    WHEN host IN ('caniuse.com','css-tricks.com') OR
        (host='developer.mozilla.org' AND regexp_matches(pathname,'^/[^/]+/docs/web/(api|css|html|javascript)(/|$)')) THEN 'A'
    WHEN host IN ('worldtimebuddy.com','savvytime.com') OR
        (host='timeanddate.com' AND regexp_matches(pathname,'^/(time/(zone|change)|worldclock)(/|$)')) THEN 'B'
    WHEN host IN ('weather-and-climate.com','en.climate-data.org') OR
        (host='weatherspark.com' AND regexp_matches(pathname,'^/(m|y|compare)/')) THEN 'C'
    WHEN host IN ('artificialanalysis.ai','llm-stats.com','openrouter.ai') AND regexp_matches(pathname,'^/models(/|$)') THEN 'D'
END AS topic
FROM hits WHERE host<>'';

SELECT (SELECT count(*) FROM a) AS pairs, (SELECT count(*) FROM q) AS english_rows,
       (SELECT count(DISTINCT txt) FROM q) AS english_prompts,
       count(DISTINCT txt) AS with_trace_url
FROM evidence;

-- Deduplicate repeated prompts across the two systems and across conversation pairs.
SELECT topic, count(DISTINCT txt) AS traced,
       count(DISTINCT txt) FILTER (WHERE linked) AS in_answer,
       count(DISTINCT txt) FILTER (WHERE linked AND model='gpt') AS gpt,
       count(DISTINCT txt) FILTER (WHERE linked AND model='gemini') AS gemini,
       count(DISTINCT txt) FILTER (WHERE linked AND model='sonar') AS sonar
FROM evidence WHERE topic IS NOT NULL GROUP BY topic ORDER BY topic;

SELECT topic,host,count(DISTINCT txt) AS traced, count(DISTINCT txt) FILTER (WHERE linked) AS in_answer
FROM evidence WHERE topic IS NOT NULL GROUP BY topic,host ORDER BY topic,host;

-- Narrower checks. A missing path implies zero hits only in this sample.
WITH checks AS (
    SELECT *, CASE
        WHEN host='timeanddate.com' AND starts_with(pathname,'/worldclock/meeting') THEN 'B meeting'
        WHEN host='timeanddate.com' AND starts_with(pathname,'/worldclock/converted') THEN 'B converted'
        WHEN host='worldtimebuddy.com' AND contains(pathname,'-to-') THEN 'B from-to'
        WHEN host='weatherspark.com' AND starts_with(pathname,'/m/') THEN 'C month'
        WHEN host='weatherspark.com' AND starts_with(pathname,'/compare/') THEN 'C comparison'
        WHEN host='artificialanalysis.ai' AND starts_with(pathname,'/models/comparisons/') THEN 'D comparison'
    END AS section FROM evidence
)
SELECT section, count(DISTINCT txt) AS traced, count(DISTINCT txt) FILTER (WHERE linked) AS in_answer
FROM checks WHERE section IS NOT NULL GROUP BY section ORDER BY section;

SELECT count(DISTINCT txt) FILTER (WHERE regexp_matches(txt,'\b(what time|current time|local time|time difference|time zone|timezone)\b')) AS time_wording
FROM evidence WHERE topic='B';

-- Domain-independent sensitivity check. The shorter subset limits incidental matches in long pastes.
CREATE OR REPLACE TEMP TABLE keywords AS
WITH prompts AS (SELECT DISTINCT txt FROM evidence),
markers AS (
    SELECT txt,length(txt) nchars,
        regexp_matches(txt,'\b(css|html5?|javascript|ecmascript|web apis?|browsers?|chrome|firefox|safari|chromium|web standards?|web platform)\b')
            AND regexp_matches(txt,'\b(compatib(le|ility)|cross.browser|browser support|polyfills?|caniuse|can i use|minimum.{0,14}version|which browsers|all (modern )?browsers|supported (by|in) (all |modern |older |the )?(web )?(browsers?|firefox|chrome|safari))\b') AS a_support,
        regexp_matches(txt,'\b(time ?zones?|daylight sav(ing|ings)( time)?|utc|gmt|dst|local time|time difference|world clock)\b')
            AND regexp_matches(txt,'\b(meet(ings?)?|schedul(e|ing)|overlap(ping)?|office hours|business hours|working hours|work hours|teams?|conference call|recurring|collaborat(e|ion))\b') AS b_meeting,
        regexp_matches(txt,'\b(weather|rainfall|precipitation|rainy|climate|temperatures?)\b')
            AND regexp_matches(txt,'\b(january|february|march|april|may|june|july|august|september|october|november|december)\b')
            AND NOT contains(txt,'climate change') AS c_month,
        regexp_matches(txt,'\b(llms?|large language models?|language models?|openrouter|deepseek|claude|gpt[- ]?[0-9]\w*|chatgpt|gemini|openai|qwen|grok|ai models?|anthropic)\b')
            AND regexp_matches(txt,'\b(token prices?|prices?|pricing|cheaper|cheapest|costs?|context (window|length|size|limit)|input (tokens?|cost)|output (tokens?|cost)|per (million|1m|token)|tokens? limit|token window|maximum tokens?)\b') AS d_pricing
    FROM prompts
)
SELECT * FROM markers;

SELECT CASE WHEN nchars<=1000 THEN 'short' ELSE 'long' END AS prompt_group,
    count(*) AS prompts, sum(a_support) AS a_support, sum(b_meeting) AS b_meeting,
    sum(c_month) AS c_month, sum(d_pricing) AS d_pricing
FROM keywords GROUP BY 1 ORDER BY 1;

SELECT topic, count(DISTINCT txt) AS traced, count(DISTINCT txt) FILTER (WHERE linked) AS in_answer
FROM evidence JOIN keywords USING(txt)
WHERE CASE topic WHEN 'A' THEN a_support WHEN 'B' THEN b_meeting WHEN 'C' THEN c_month WHEN 'D' THEN d_pricing END
GROUP BY topic ORDER BY topic;

-- Exploratory path search across all hosts, including ones outside the initial panels.
WITH matches AS (
    SELECT *, CASE
        WHEN regexp_matches(pathname,'(browser[-_]compatib|browser[-_]support|cross[-_]browser|browsercompatib)') THEN 'A browser'
        WHEN regexp_matches(pathname,'(worldclock/meeting|time[-_]?zone[-_](meet|overlap)|meeting[-_]time[-_]zone|meeting[-_]planner)') THEN 'B meeting'
        WHEN regexp_matches(pathname,'(compare[-_](climate|weather)|climate[-_](compare|comparison))')
            OR (host='weatherspark.com' AND starts_with(pathname,'/compare/')) THEN 'C comparison'
        WHEN regexp_matches(pathname,'^/models/(compare|comparisons)/') THEN 'D comparison'
    END AS kind FROM evidence JOIN keywords USING(txt)
)
SELECT kind,coalesce(host,'All') AS site,count(DISTINCT txt) AS traced,
    count(DISTINCT txt) FILTER (WHERE linked) AS in_answer,
    count(DISTINCT txt) FILTER (WHERE linked AND d_pricing AND kind='D comparison') AS with_price_marker,
    count(DISTINCT txt) FILTER (WHERE linked AND model='gpt') AS gpt,
    count(DISTINCT txt) FILTER (WHERE linked AND model='gemini') AS gemini,
    count(DISTINCT txt) FILTER (WHERE linked AND model='sonar') AS sonar
FROM matches WHERE kind IS NOT NULL
GROUP BY GROUPING SETS ((kind),(kind,host)) ORDER BY kind,site;
