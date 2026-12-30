import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.util.Arrays;

// Keep the Minecraft credential out of process listings and JVM command lines.
// Run in the application classloader so Fabric can inspect the usual classpath.
public final class HarborStart {
    public static void main(String[] args) throws Exception {
        String[] game = Arrays.copyOfRange(args, 1, args.length);
        int pos = Arrays.asList(game).indexOf("--accessToken");
        if (pos < 0 || !"FROM_STDIN".equals(game[pos + 1])) throw new IllegalArgumentException();
        try (BufferedReader input = new BufferedReader(new InputStreamReader(System.in, "US-ASCII"))) {
            String token = input.readLine();
            if (token == null || token.isEmpty()) throw new IllegalStateException();
            game[pos + 1] = token;
        }
        Class.forName(args[0]).getMethod("main", String[].class).invoke(null, (Object) game);
    }
}
