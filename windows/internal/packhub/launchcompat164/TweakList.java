package harbor.compat;
import java.util.AbstractList;
import java.util.List;
import java.util.Map;
import cpw.mods.fml.relauncher.IFMLLoadingPlugin;
import net.minecraft.launchwrapper.ITweaker;
import net.minecraft.launchwrapper.Launch;

// Use List's default sort (write sorted entries via set) on the same backing
// array, so Forge's in-place sort preserves LaunchWrapper's active iterator.
@IFMLLoadingPlugin.MCVersion("1.6.4")
public final class TweakList extends AbstractList<ITweaker> implements IFMLLoadingPlugin {
    private final List<ITweaker> tweaks;

    @SuppressWarnings("unchecked")
    public TweakList() {
        tweaks = (List<ITweaker>) Launch.blackboard.get("Tweaks");
        if (tweaks instanceof java.util.ArrayList) Launch.blackboard.put("Tweaks", this);
    }
    public ITweaker get(int index) { return tweaks.get(index); }
    public int size() { return tweaks.size(); }
    public ITweaker set(int index, ITweaker value) { return tweaks.set(index, value); }
    public void add(int index, ITweaker value) { tweaks.add(index, value); modCount++; }
    public ITweaker remove(int index) { ITweaker result = tweaks.remove(index); modCount++; return result; }

    public String[] getLibraryRequestClass() { return new String[0]; }
    public String[] getASMTransformerClass() { return new String[0]; }
    public String getModContainerClass() { return null; }
    public String getSetupClass() { return null; }
    public void injectData(Map<String,Object> data) {}
}
