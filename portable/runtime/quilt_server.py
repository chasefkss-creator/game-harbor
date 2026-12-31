"""One pinned Quilt server profile. No installer, scripts or wildcard class paths."""
import hashlib
import os

if __package__:
    from . import catalog
else:
    import catalog

# https://meta.quiltmc.org/v3/versions/loader/1.21.1/0.27.1/server/json
# Libraries in launch order, checked against each published Maven .jar.sha256.
KEY = ("1.21.1", "Quilt 0.27.1")
MAIN = "org.quiltmc.loader.impl.launch.knot.KnotServer"
# Mojang object 59353fb40c36d304f2035d51e7d6e6baa98dc05c.
SERVER = ("server.jar", "e3bc55693e93cda0188f2e60aea28113fc647c5e85a15fa3d1b347349231b4bb", 51627615)
LIBRARIES = (
    ("maven.fabricmc.net", "/net/fabricmc/sponge-mixin/0.15.4+mixin.0.8.7/sponge-mixin-0.15.4+mixin.0.8.7.jar",
     "4631f67da980ae2ac9e6e285a7df4680645e2f37a6a14acc775f97982162c2a2", 1494834),
    ("maven.quiltmc.org", "/repository/release/org/quiltmc/quilt-json5/1.0.4+final/quilt-json5-1.0.4+final.jar",
     "c07d781820af7dc304de7c7fda9c4dd9c479851d451b1cb473851d6af226ac37", 25897),
    ("maven.fabricmc.net", "/org/ow2/asm/asm/9.7.1/asm-9.7.1.jar",
     "8cadd43ac5eb6d09de05faecca38b917a040bb9139c7edeb4cc81c740b713281", 126093),
    ("maven.fabricmc.net", "/org/ow2/asm/asm-analysis/9.7.1/asm-analysis-9.7.1.jar",
     "85b29371884ba31bb76edf22323c2c24e172c3267a67152eba3d1ccc2e041ef2", 35126),
    ("maven.fabricmc.net", "/org/ow2/asm/asm-commons/9.7.1/asm-commons-9.7.1.jar",
     "9a579b54d292ad9be171d4313fd4739c635592c2b5ac3a459bbd1049cddec6a0", 73459),
    ("maven.fabricmc.net", "/org/ow2/asm/asm-tree/9.7.1/asm-tree-9.7.1.jar",
     "9929881f59eb6b840e86d54570c77b59ce721d104e6dfd7a40978991c2d3b41f", 51939),
    ("maven.fabricmc.net", "/org/ow2/asm/asm-util/9.7.1/asm-util-9.7.1.jar",
     "f885be71b5c90556f5f1ad1c4f9276b29b96057c497d46666fe4ddbec3cb43c6", 94519),
    ("maven.quiltmc.org", "/repository/release/org/quiltmc/quilt-config/1.3.1/quilt-config-1.3.1.jar",
     "f91ed67bfff06aba7820b758304edaeb613f2939df3045a60252ce6085dd4617", 155315),
    ("maven.quiltmc.org", "/repository/release/org/quiltmc/quilt-loader/0.27.1/quilt-loader-0.27.1.jar",
     "bdb27521ee0522c050dc189b9e27e537b59088165ee340c85d2c745b918ca03b", 2489817),
    ("maven.quiltmc.org", "/repository/release/org/quiltmc/hashed/1.21.1/hashed-1.21.1.jar",
     "efb6f3a6b82d9a8d30ca5d4fce2a699347bd8fb0fe21d0734107d159ed9324cb", 913310),
    ("maven.fabricmc.net", "/net/fabricmc/intermediary/1.21.1/intermediary-1.21.1.jar",
     "6059157dfb4a536ec151697004f74f6004b7d346b289c2f89849e0e585aa36fa", 657725),
)
PINS = tuple((path.rsplit("/", 1)[1], digest, size) for _, path, digest, size in LIBRARIES)
RECEIPT = hashlib.sha512(repr((MAIN, PINS)).encode()).hexdigest()


def download(folder):
    for host, path, digest, size in LIBRARIES:
        try:
            data = catalog._read(host, path, size, timeout=30)
        except ValueError:
            raise ValueError("Could not download the Quilt server libraries. Check the connection and try again.") from None
        if len(data) != size or hashlib.sha256(data).hexdigest() != digest:
            raise ValueError("A Quilt server library failed verification.")
        with (folder / path.rsplit("/", 1)[1]).open("xb") as out:
            out.write(data)


def arguments():
    return ["-cp", os.pathsep.join([name for name, _, _ in PINS] + ["server.jar"]), MAIN]
