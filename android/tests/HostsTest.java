package app.gameharbor.mobile;

import java.util.Arrays;
import java.util.List;

/** JVM test. Only synthetic URLs, no browser, Android API calls or network. */
public final class HostsTest {
    private static String letters(int length) {
        return new String(new char[length]).replace('\0', 'A');
    }
    private static void expect(boolean ok) {
        if (!ok) throw new AssertionError();
    }
    public static void main(String[] args) {
        String win = "http://192.168.50.148:18880/";
        String linux = "http://10.1.0.8:8798";
        String token = letters(43);
        String link = win + "#" + letters(26);
        String friend = linux + "/friends#join=" + token;
        String pair = linux + "/join#" + token;
        String night = linux + "/play#night=" + letters(32).toLowerCase(java.util.Locale.ROOT);
        expect(Hosts.extract("Join our game!\n" + link + "\nTonight").equals(link));
        expect(Hosts.extract("Join: <" + friend + ">.").equals(friend));
        expect(Hosts.extract("Open (" + pair + ")").equals(pair));
        expect(Hosts.isInvitation("https://172.16.0.1:18889/#" + letters(64)));
        expect(Hosts.isInvitation("http://172.31.255.5:8808/join#" + token));
        for (String game : new String[]{"valheim","zomboid","palworld"}) {
            expect(Hosts.isInvitation(linux + "/play#" + game + ".012345ABCDEF"));
        }
        expect(Hosts.guestPage(link,true).equals(win));
        expect(Hosts.guestPage(friend,true).equals(linux + "/friends"));
        expect(Hosts.guestPage(night,true).equals(linux + "/harbor"));
        expect(Hosts.guestPage(pair,true).equals(linux + "/harbor"));
        for (String invalid : new String[]{null,"",win,linux+"/friends",linux+"/harbor",
                linux+"/open#"+token, linux+"/friends#connect="+token,win+"#move="+letters(26),
                pair+"?", pair+"/file", pair+"@evil.org", pair+"%0a", friend+"A", night+"?",
                linux+"/play#night=1234",win+"#abcd",linux+"/friends#join=A",
                pair.replace("8798","18880"),link.replace("18880","18890"),
                link.replace("http:","intent:"),link.replace("http:","javascript:"),
                link.replace("192.168.50.148","host.internal"),link.replace("192.168.50.148","192.168.2.2@10.1.1.1"),
                friend+" "+link,"https://invalid/?url="+link, "redirect="+friend, "abc"+link}) {
            expect(Hosts.extract(invalid).isEmpty());
        }
        for (String badHost : new String[]{"127.0.0.1","0.0.0.0","169.254.0.4","192.169.1.2","172.15.1.5",
                "172.32.0.3","8.8.8.8","10.1.300.4","010.1.1.1","10.1.01.1","10.1.1.1.","10.1.0.8.evil",
                "192.168.0.1:443@192.168.0.5","[::1]","0xa000001","167772161"}) {
            expect(!Hosts.isInvitation(pair.replace("10.1.0.8",badHost)));
        }
        List<String> history = Hosts.recent(link+"\n"+friend+"\n"+linux+"/friends\n"+linux+"/harbor\n"+win+"\n"+win);
        expect(history.equals(Arrays.asList(linux+"/friends",win)));
        StringBuilder many = new StringBuilder();
        for(int i=1;i<=20;i++) many.append("http://192.168.0.").append(i).append(":18880/\n");
        expect(Hosts.recent(many.toString()).size()==12);
        System.out.println("Invitation parsing, private guest routes, rejection and token-free history passed");
    }
}
