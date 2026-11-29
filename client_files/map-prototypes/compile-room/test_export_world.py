import struct
import unittest

from export_world import encode_bsp_nodes


class BSPEncodingTest(unittest.TestCase):
    def test_places_legacy_negative_child_before_positive_child(self):
        nodes = [(0, 2, 1), (1, -1, -2), (2, -2, -1)]
        walls = [(1, 0, 0), (0, 1, 0), (0, 0, 1)]

        packed = encode_bsp_nodes(nodes, [0, 1, 2], walls)

        root, negative, positive = struct.iter_unpack("<II", packed)
        self.assertEqual(root, (0, 2))
        self.assertEqual(negative, (2, 0x68000000))
        self.assertEqual(positive, (1, 0x64000000))


if __name__ == "__main__":
    unittest.main()
