import unittest

from vidora import admin


class PrivateHttpEndpointTests(unittest.TestCase):
    def test_accepts_http_for_private_ipv4_networks(self):
        urls = (
            "http://10.0.0.1:8317/v1",
            "http://172.16.0.1/v1",
            "http://172.31.255.254/v1",
            "http://192.168.1.10/v1",
            "http://100.110.146.34:8317/v1",
            "http://[::ffff:6440:1]/v1",
        )
        for url in urls:
            with self.subTest(url=url):
                self.assertEqual(admin._base_url(url), url)

    def test_does_not_allow_http_outside_private_ipv4_networks(self):
        urls = (
            "http://8.8.8.8/v1",
            "http://100.63.255.255/v1",
            "http://100.128.0.1/v1",
            "http://172.15.255.255/v1",
            "http://172.32.0.1/v1",
        )
        for url in urls:
            with self.subTest(url=url):
                with self.assertRaises(admin.AdminError):
                    admin._base_url(url)

    def test_https_remains_available_for_public_hosts(self):
        url = "https://api.example.com/v1"
        self.assertEqual(admin._base_url(url), url)


if __name__ == "__main__":
    unittest.main()
