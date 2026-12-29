package app.gameharbor.mobile;

final class Community {
    static { System.loadLibrary("harbor"); }
    private Community() {}
    static native byte[] exchange(byte[] home, byte[] request);
    static native void closeClient();
}
