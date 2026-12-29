package app.gameharbor.mobile;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.net.Uri;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** Browser handoff only. The external browser owns pairing, credentials and cookies. */
public final class Hosts {
    private Hosts() {}

    private static final String STORE = "guest-hosts", RECENT = "recent";
    private static final int LIMIT = 12;
    private static final Pattern SCHEME = Pattern.compile("(?i)https?://");
    // Literal canonical IPv4 only. No authority parsing, redirects, decoding or DNS here.
    private static final String OCTET = "(0|[1-9][0-9]{0,2})";
    private static final Pattern URL = Pattern.compile("https?://" + OCTET + "\\." + OCTET
            + "\\." + OCTET + "\\." + OCTET + ":(1888[0-9]|8798|8808)(/[^\\s]{0,96})");
    private static final Pattern NIGHT = Pattern.compile("/#[A-Z2-7]{26,64}");
    private static final Pattern PAIR = Pattern.compile("/(?:join#|friends#join=)[A-Za-z0-9_-]{43}");
    private static final Pattern PLAY = Pattern.compile("/play#(?:night=[a-f0-9]{32}|(?:valheim|zomboid|palworld)\\.[0-9A-F]{12})");

    // Return an origin and a fixed guest path. Fragments never enter persistent state.
    static String guestPage(String url, boolean invite) {
        if (url == null || url.length() > 160) return "";
        Matcher match = URL.matcher(url);
        if (!match.matches()) return "";
        int a = Integer.parseInt(match.group(1)), b = Integer.parseInt(match.group(2));
        if (b > 255 || Integer.parseInt(match.group(3)) > 255 || Integer.parseInt(match.group(4)) > 255
                || !(a == 10 || a == 172 && b >= 16 && b <= 31 || a == 192 && b == 168)) return "";
        String origin = url.substring(0, match.start(6)), route = match.group(6);
        boolean windows = match.group(5).startsWith("1888");
        if (!invite) {
            boolean valid = windows ? route.equals("/") : route.equals("/friends") || route.equals("/harbor");
            return valid ? url : "";
        }
        if (windows) return NIGHT.matcher(route).matches() ? origin + "/" : "";
        if (PAIR.matcher(route).matches()) return origin + (route.startsWith("/friends") ? "/friends" : "/harbor");
        return PLAY.matcher(route).matches() ? origin + "/harbor" : "";
    }

    /** Find one unambiguous invitation. Reject embedded destinations and URL suffixes. */
    public static String extract(String text) {
        if (text == null || text.length() > 32768) return "";
        Matcher scheme = SCHEME.matcher(text);
        if (!scheme.find()) return "";
        int start = scheme.start(), schemeEnd = scheme.end();
        if (scheme.find()) return "";
        char before = start == 0 ? ' ' : text.charAt(start - 1);
        if (!Character.isWhitespace(before) && before != '<' && before != '(') return "";
        int end = schemeEnd;
        while (end < text.length() && !Character.isWhitespace(text.charAt(end))) end++;
        String candidate = text.substring(start, end);
        if (candidate.endsWith(".") || candidate.endsWith(",")) candidate = candidate.substring(0, candidate.length() - 1);
        if ((before == '<' && candidate.endsWith(">")) || (before == '(' && candidate.endsWith(")"))) {
            candidate = candidate.substring(0, candidate.length() - 1);
        }
        candidate = candidate.substring(0, schemeEnd - start).toLowerCase(java.util.Locale.ROOT)
                + candidate.substring(schemeEnd - start);
        return guestPage(candidate, true).isEmpty() ? "" : candidate;
    }

    public static boolean isInvitation(String text) {
        return !extract(text).isEmpty();
    }

    // Newest first, at most one return page per origin. Revalidate even private preferences.
    static List<String> recent(String pages) {
        Map<String, String> result = new LinkedHashMap<>();
        for (String page : pages.split("\n")) {
            if (guestPage(page, false).isEmpty()) continue;
            String origin = page.substring(0, page.lastIndexOf('/'));
            if (!result.containsKey(origin)) result.put(origin, page);
            if (result.size() == LIMIT) break;
        }
        return new ArrayList<>(result.values());
    }

    private static SharedPreferences preferences(Activity activity) {
        return activity.getSharedPreferences(STORE, Context.MODE_PRIVATE);
    }

    /** Call only on a user tap. Only previously opened hosts can be revisited without an invite. */
    public static void open(Activity activity, String text) {
        SharedPreferences prefs = preferences(activity);
        String pages = prefs.getString(RECENT, "");
        String target = extract(text);
        String page = guestPage(target, true);
        if (page.isEmpty()) {
            page = guestPage(text, false);
            if (page.isEmpty() || !recent(pages).contains(page)) {
                throw new IllegalArgumentException("Paste one private Game Harbor invitation from your home network.");
            }
            target = page;
        }
        Intent intent = new Intent(Intent.ACTION_VIEW, Uri.parse(target));
        intent.addCategory(Intent.CATEGORY_BROWSABLE);
        intent.addFlags(Intent.FLAG_ACTIVITY_EXCLUDE_FROM_RECENTS);
        try {
            activity.startActivity(intent);
        } catch (ActivityNotFoundException | SecurityException e) {
            throw new IllegalStateException("Choose a browser on this phone and try again.");
        }
        // A successful handoff cannot attest that the browser redeemed the invitation.
        prefs.edit().putString(RECENT, String.join("\n", recent(page + "\n" + pages))).apply();
    }

    public static String saved(Activity activity) {
        JSONArray hosts = new JSONArray();
        for (String page : recent(preferences(activity).getString(RECENT, ""))) {
            String host = page.substring(page.indexOf("://") + 3, page.lastIndexOf('/'));
            String kind = page.endsWith("/") ? "Windows" : "Linux";
            Map<String, String> item = new LinkedHashMap<>();
            item.put("label", kind + " · " + host);
            item.put("url", page);
            hosts.put(new JSONObject(item));
        }
        return hosts.toString();
    }

    public static void clear(Activity activity) {
        preferences(activity).edit().remove(RECENT).apply();
    }
}
